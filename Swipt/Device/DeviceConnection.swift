import Foundation
import LibSwipt
import Perception
import SwipDebugKit
import os

@Perceptible
final class DeviceConnection {
    nonisolated private static let logger = Logger(subsystem: Bundle.main.bundleIdentifier ?? "Swipt", category: "device")

    static var purpose: String { String(localized: "Swipt needs access to developer services to automate this device.") }

    enum Access: Equatable {
        case checking
        case blocked(SwipDebugError)
        case authorized
    }

    enum AuthorizationCheck {
        case restore
        case foreground
        case retry
    }

    @PerceptionIgnored private let core: LibSwiptPlatform
    private var check: AuthorizationCheck?
    private(set) var access: Access

    var isChecking: Bool { check != nil }
    var isAuthorized: Bool { access == .authorized }
    private var autoUnlock: AutoUnlockSettings { .shared }

    init(_ core: LibSwiptPlatform) {
        self.core = core
        access = UnsandboxedPlatform.isActive ? .authorized : .checking
    }

    private var shouldAsk: Bool {
        check == .retry || check == .foreground && !AutomatedSetupView.isRequested && !isAuthorized && access != .blocked(.notAuthorized)
    }

    func refreshAuthorization(_ mode: AuthorizationCheck = .foreground) {
        guard !UnsandboxedPlatform.isActive else { return }
        if mode == .restore, isAuthorized || AutomatedSetupView.isRequested { return }
        if isChecking {
            if check == .restore, mode == .foreground { check = .foreground }
            return
        }
        if mode == .retry { access = .checking }
        check = mode
        updateSettings()
        Task {
            defer {
                check = nil
                updateSettings()
            }
            do {
                switch try await SwipDebug.availability() {
                case .notInstalled:
                    access = .blocked(.notInstalled)
                case .installed:
                    access = .blocked(.notRunning)
                case .unavailable(let reason):
                    access = .blocked(.notReady(reason))
                case .running:
                    if !shouldAsk {
                        switch try await SwipDebug.authorizationStatus() {
                        case .authorized:
                            access = .authorized
                            return
                        case .denied:
                            access = .blocked(.denied)
                            return
                        case .notDetermined:
                            guard shouldAsk else {
                                if check != .restore { access = .blocked(.notAuthorized) }
                                return
                            }
                        }
                    }
                    try await SwipDebug.requestAuthorization(purpose: Self.purpose)
                    access = .authorized
                }
            } catch SwipDebugError.canceled {
                access = .blocked(.notAuthorized)
            } catch {
                access = .blocked(SwipDebugError(error))
            }
        }
    }

    func connectionFailed(_ error: any Error) {
        guard !isChecking, let error = error as? SwipDebugError else { return }
        switch error {
        case .notInstalled, .notRunning, .notAuthorized, .denied, .localNetworkDenied, .notReady:
            access = .blocked(error)
            updateSettings()
        default:
            break
        }
    }

    private var unavailableReason: String? {
        switch access {
        case .checking: return SwipDebugError.notAuthorized.localizedDescription
        case .blocked(let error): return error.message
        case .authorized: break
        }
        if autoUnlock.problem != nil {
            return String(localized: "Check Settings › Automatic Unlock.")
        }
        return nil
    }

    var isAvailable: Bool { unavailableReason == nil }

    func observeSettings() {
        withPerceptionTracking {
            _ = (autoUnlock.isEnabled, autoUnlock.passcode, autoUnlock.passcodeType)
        } onChange: { [weak self] in
            DispatchQueue.main.async { self?.observeSettings() }
        }
        updateSettings()
    }

    private func updateSettings() {
        let settings = LibSwiptDeviceSettings()
        settings.unavailableReason = unavailableReason ?? ""
        settings.checkingAuthorization = isChecking && !isAuthorized
        settings.autoUnlockPasscode = autoUnlock.isEnabled && autoUnlock.problem == nil ? autoUnlock.passcode : ""
        settings.autoUnlockPasscodeType = autoUnlock.passcodeType.rawValue
        do {
            try core.update(settings)
        } catch {
            Self.logger.error("Configure the device: \(error, privacy: .public)")
        }
    }
}

nonisolated extension SwipDebugError {
    init(_ error: any Error) {
        self = error as? Self ?? .unavailable(diagnostics: AlertState.message(of: error))
    }

    var message: String {
        if case .unavailable(let diagnostics) = self, !diagnostics.isEmpty {
            return diagnostics
        }
        return localizedDescription
    }
}
