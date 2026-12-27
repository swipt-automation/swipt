import Perception
import SwipDebugKit
import SwiftUI
import UIKit

struct SetupView: View {
    static var isNeeded: Bool {
        !Platform.shared.device.isAuthorized || !AutoUnlockSettings.shared.isDecided
    }

    private let device = Platform.shared.device

    @Environment(\.openURL) private var openURL

    var body: some View {
        WithPerceptionTracking {
            NavigationStack {
                if device.isAuthorized {
                    AutoUnlockSetupView {}
                } else {
                    authorization
                        .onChangeCompat(of: device.access, initial: true) { access in
                            if case .blocked(let error) = access {
                                switch error {
                                case .notInstalled, .notRunning, .notAuthorized: break
                                default: report(error)
                                }
                            }
                        }
                }
            }
        }
    }

    private var authorization: some View {
        SetupPage("link", Text("Connect to SwipDebug"), description: Text(verbatim: DeviceConnection.purpose)) {
            if device.isChecking || device.access == .checking {
                ProgressView()
            }
        } actions: {
            if case .blocked(let error) = device.access {
                Group {
                    switch error {
                    case .notInstalled:
                        SetupPrimaryButton(title: Text("Get SwipDebug")) {
                            openURL(URL(string: "https://github.com/swipt-automation/SwipDebug#installation")!)
                        }
                    case .notRunning:
                        SetupPrimaryButton(title: Text("Open SwipDebug"), action: openSwipDebug)
                    default:
                        SetupPrimaryButton(title: Text("Continue")) {
                            device.refreshAuthorization(.retry)
                        }
                    }
                }
                .disabled(device.isChecking)
                .accessibilityIdentifier("swipdebug-setup")
            }
        }
    }

    private func openSwipDebug() {
        Task {
            do {
                try await SwipDebug.open()
            } catch {
                device.connectionFailed(error)
                ErrorAlert.shared.report(String(localized: "Couldn’t Open “\("SwipDebug")”"), error: error)
            }
        }
    }

    private func report(_ error: SwipDebugError) {
        var failure = AlertState(String(localized: "Couldn’t Connect to SwipDebug"), errorMessage: error.message)
        switch error {
        case .denied, .notReady:
            failure.actions.insert(.init(label: String(localized: "Open SwipDebug"), role: nil, perform: openSwipDebug), at: 0)
        case .localNetworkDenied:
            failure.actions.insert(.init(label: String(localized: "Open Settings"), role: nil) {
                openURL(URL(string: UIApplication.openSettingsURLString)!)
            }, at: 0)
        default: break
        }
        ErrorAlert.shared.report(failure)
    }
}

struct AutomatedSetupView: View {
    static let isRequested = ProcessInfo.processInfo.arguments.contains("--setup")

    let finished: () -> Void

    var body: some View {
        SetupPage("gearshape.2", Text("Setting Up Swipt")) {
            ProgressView()
                .controlSize(.large)
        } actions: {
        }
        .task {
            await SetupPermissions.request()
            finished()
        }
    }
}
