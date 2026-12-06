import XCTest

/// Include this file in the app's signed UI test bundle.
final class IOSOTAControls: XCTestCase {
    private struct Step: Decodable {
        enum Action: String, Decodable { case inspect, tap, type, expect }
        let action: Action
        let id: String?
        let text: String?
        let label: String?

        func validate() throws {
            let needsID = action != .inspect
            guard needsID == (id != nil), id?.isEmpty != true,
                  (action == .type) == (text != nil),
                  label == nil || action == .expect else {
                throw ControlError("Invalid arguments for \(action.rawValue)")
            }
        }
    }

    private struct ControlError: LocalizedError {
        let errorDescription: String?
        init(_ message: String) { errorDescription = message }
    }

    private struct Node: Encodable {
        let id: String
        let label: String
        let type: UInt
        let frame: CGRect
        let children: [Node]

        @MainActor init(_ snapshot: any XCUIElementSnapshot) {
            id = snapshot.identifier
            label = snapshot.elementType == .secureTextField ? "" : snapshot.label
            type = snapshot.elementType.rawValue
            frame = snapshot.frame
            children = snapshot.children.map(Node.init)
        }
    }

    @MainActor func testPerformActions() throws {
        let env = ProcessInfo.processInfo.environment
        guard let input = env["IOS_OTA_UI_ACTIONS"] else { throw XCTSkip("No UI actions requested") }
        let bundle = try XCTUnwrap(env["IOS_OTA_UI_APP"])
        let steps = try JSONDecoder().decode([Step].self, from: Data(input.utf8))
        guard !steps.isEmpty, !bundle.isEmpty else { throw ControlError("Missing app or actions") }
        for step in steps { try step.validate() }
        continueAfterFailure = false
        let app = XCUIApplication(bundleIdentifier: bundle)
        app.activate()
        for (index, step) in steps.enumerated() {
            try XCTContext.runActivity(named: "Step \(index + 1): \(step.action.rawValue)") { _ in
                guard let id = step.id else {
                    let tree = try Node(app.snapshot())
                    let attachment = XCTAttachment(data: try JSONEncoder().encode(tree), uniformTypeIdentifier: "public.json")
                    attachment.name = "controls-\(index + 1).json"
                    attachment.lifetime = .keepAlways
                    add(attachment)
                    return
                }
                let query = app.descendants(matching: .any).matching(NSPredicate(format: "identifier == %@", id))
                guard query.firstMatch.waitForExistence(timeout: 5), query.count == 1 else {
                    throw ControlError("Expected one control with identifier '\(id)', found \(query.count)")
                }
                let element = query.element
                if step.action == .expect {
                    if let label = step.label, !element.wait(for: \.label, toEqual: label, timeout: 5) {
                        throw ControlError("Unexpected label on '\(id)'")
                    }
                    return
                }
                guard element.isEnabled, element.isHittable else { throw ControlError("Control '\(id)' cannot be tapped") }
                if step.action == .type, ![.textField, .secureTextField, .searchField, .textView].contains(element.elementType) {
                    throw ControlError("Control '\(id)' is not a text input")
                }
                element.tap()
                if let text = step.text { element.typeText(text) }
            }
        }
    }
}
