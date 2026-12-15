import Network
import SwiftUI

@main
struct ControlFixture: App {
    @State private var swapped = false
    @State private var selection = "Ready"
    @State private var draft = ""
    @State private var password = ""
    @State private var route = "Checking"
    @State private var count = 0

    var body: some Scene {
        WindowGroup {
            Form {
                Section("Control Fixture") {
                    Text(route).accessibilityIdentifier("route")
                    Text(selection).accessibilityIdentifier("result")
                    Button("Reorder") { swapped.toggle() }
                        .accessibilityIdentifier("reorder")
                    ForEach(swapped ? ["Second", "First"] : ["First", "Second"], id: \.self) { title in
                        Button("Choose") {
                            count += 1
                            selection = "\(title) \(count)"
                        }
                        .accessibilityIdentifier(title.lowercased())
                    }
                }
                Section("Input") {
                    TextField("Draft", text: $draft)
                        .autocorrectionDisabled()
                        .textInputAutocapitalization(.never)
                        .accessibilityIdentifier("draft")
                    Text(draft.isEmpty ? "Empty" : draft)
                        .accessibilityIdentifier("echo")
                    SecureField("Protected", text: $password)
                        .accessibilityIdentifier("protected")
                }
            }
            .scrollIndicators(.hidden)
            .statusBarHidden(true)
            .task {
                let monitor = NWPathMonitor()
                defer { monitor.cancel() }
                for await path in monitor {
                    let wifi = path.usesInterfaceType(.wifi)
                    let cell = path.usesInterfaceType(.cellular)
                    switch (path.status, wifi, cell) {
                    case (.satisfied, true, true): route = "Mixed"
                    case (.satisfied, true, false): route = "Wi-Fi"
                    case (.satisfied, false, true): route = "Cellular"
                    case (.satisfied, false, false): route = "Other"
                    default: route = "Offline"
                    }
                }
            }
        }
    }
}
