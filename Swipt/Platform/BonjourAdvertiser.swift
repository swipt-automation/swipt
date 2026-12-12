import Foundation
import dnssd
import os

final class BonjourAdvertiser {
    var onDenied: (() -> Void)?

    nonisolated private static let logger = Logger(subsystem: Bundle.main.bundleIdentifier ?? "Swipt", category: "discovery")

    private struct Service {
        let name: String
        let type: String
        let port: Int
        let record: Data
    }

    private var reference: DNSServiceRef?
    private var service: Service?
    private var retry: Task<Void, Never>?
    private var retryDelay = BonjourAdvertiser.minRetryDelay

    func start(name: String, type: String, port: Int, txt: [String: String]) {
        stop()
        let record = txt.reduce(into: Data()) { record, entry in
            let item = Data("\(entry.key)=\(entry.value)".utf8)
            record.append(UInt8(item.count))
            record.append(item)
        }
        service = Service(name: Self.instanceName(name), type: type, port: port, record: record)
        register()
    }

    func stop() {
        retry?.cancel()
        retry = nil
        retryDelay = Self.minRetryDelay
        release()
        service = nil
    }

    private func release() {
        if let reference {
            DNSServiceRefDeallocate(reference)
        }
        reference = nil
    }

    private func register() {
        guard let service else { return }
        let context = Unmanaged.passUnretained(self).toOpaque()
        var serviceReference: DNSServiceRef?
        let error = service.record.withUnsafeBytes { buffer in
            DNSServiceRegister(
                &serviceReference, 0, 0, service.name, service.type, nil, nil, UInt16(service.port).bigEndian, UInt16(buffer.count),
                buffer.baseAddress,
                { _, _, errorCode, _, _, _, context in
                    guard let context else { return }
                    let advertiser = Unmanaged<BonjourAdvertiser>.fromOpaque(context).takeUnretainedValue()
                    MainActor.assumeIsolated {
                        advertiser.registered(errorCode)
                    }
                }, context)
        }
        guard error == kDNSServiceErr_NoError, let serviceReference else {
            lost(error)
            return
        }
        reference = serviceReference
        let dispatchError = DNSServiceSetDispatchQueue(serviceReference, .main)
        if dispatchError != kDNSServiceErr_NoError {
            lost(dispatchError)
        }
    }

    private func registered(_ errorCode: DNSServiceErrorType) {
        guard reference != nil else { return }
        guard errorCode != kDNSServiceErr_NoError else {
            retryDelay = Self.minRetryDelay
            return
        }
        // mDNSResponder decides local network access once per request and never reevaluates it, so a denied
        // registration stays dead until it is registered again (iOS 27.3 24C65, _handle_regservice_request_with_trust).
        lost(errorCode)
        if errorCode == kDNSServiceErr_PolicyDenied {
            onDenied?()
        }
    }

    private func lost(_ errorCode: DNSServiceErrorType) {
        guard let service else { return }
        release()
        let delay = retryDelay
        retryDelay = min(delay * 2, Self.maxRetryDelay)
        Self.logger.error("Advertise \(service.type, privacy: .public): error \(errorCode), registering again in \(delay) s")
        retry = Task {
            try? await Task.sleep(seconds: delay)
            guard !Task.isCancelled else { return }
            retry = nil
            register()
        }
    }

    private static let minRetryDelay: TimeInterval = 1
    private static let maxRetryDelay: TimeInterval = 60
    private static let maxNameLength = 63

    private static func instanceName(_ name: String) -> String {
        guard name.utf8.count > maxNameLength else { return name }
        var result = ""
        var length = 0
        for character in name {
            length += character.utf8.count
            guard length <= maxNameLength else { break }
            result.append(character)
        }
        while result.last?.isWhitespace == true {
            result.removeLast()
        }
        return result
    }
}
