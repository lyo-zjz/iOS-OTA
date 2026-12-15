import Network
import SwiftUI

@main
struct ControlFixture: App {
    @State private var swapped = false
    @State private var selection = "Ready"
    @State private var draft = ""
    @State private var messages: [String] = []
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
                Section("Local Chat") {
                    ForEach(messages.enumerated(), id: \.offset) { index, message in
                        Text(message)
                            .accessibilityIdentifier("message-\(index + 1)")
                    }
                    HStack {
                        TextField("Draft", text: $draft)
                            .autocorrectionDisabled()
                            .textInputAutocapitalization(.never)
                            .accessibilityIdentifier("draft")
                        Button("Send", systemImage: "arrow.up.circle.fill") {
                            messages.append(draft)
                            draft = ""
                        }
                        .labelStyle(.iconOnly)
                        .buttonStyle(.borderless)
                        .font(.title2)
                        .accessibilityIdentifier("send")
                        .disabled(draft.isEmpty)
                    }
                    Text(draft.isEmpty ? "Empty" : draft)
                        .accessibilityIdentifier("echo")
                    Text("Sent \(messages.count)")
                        .accessibilityIdentifier("sent-count")
                }
                Section {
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
