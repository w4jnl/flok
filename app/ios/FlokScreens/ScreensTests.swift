import XCTest

/// The README's phone screenshots, not a test of behaviour: assets/demo/phone.sh runs a relay
/// with made-up instances, then this walks the app through the screens worth showing and writes
/// each as a PNG to FLOK_SHOTS. A push is asked of the script by a file (`push`) there, since
/// only `simctl push` reaches the simulator. Its own scheme, so `make ios-test` never runs it.
@MainActor
final class ScreensTests: XCTestCase {
    private let env = ProcessInfo.processInfo.environment
    private lazy var shots = env["FLOK_SHOTS"] ?? NSTemporaryDirectory()
    private let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")

    func testScreens() throws {
        let relay = try XCTUnwrap(env["FLOK_RELAY"], "FLOK_RELAY: the relay to show")
        let token = try XCTUnwrap(env["FLOK_DEVICE_TOKEN"], "FLOK_DEVICE_TOKEN: one of its device tokens")
        let app = XCUIApplication()
        app.launchArguments = ["-relayURL", relay, "-deviceToken", token]
        app.launch()
        XCTAssertTrue(app.staticTexts["office"].waitForExistence(timeout: 15), "the instances never arrived")
        sleep(2)
        shot("list")

        // notifications allowed, and their settings
        app.buttons["Settings"].tap()
        for _ in 0..<6 where !app.buttons["Enable notifications"].isHittable { app.swipeUp() } // below the fold
        if app.buttons["Enable notifications"].waitForExistence(timeout: 5) {
            app.buttons["Enable notifications"].tap()
            let allow = springboard.alerts.buttons["Allow"]
            if allow.waitForExistence(timeout: 5) { allow.tap() }
        }
        if app.buttons["Filters and sounds"].waitForExistence(timeout: 5) {
            app.buttons["Filters and sounds"].tap()
            sleep(1)
            shot("settings")
        }

        // the agent waiting on you, its screen live
        app.terminate()
        app.launchArguments = ["-relayURL", relay, "-deviceToken", token, "-open", "home:%3"]
        app.launch()
        XCTAssertTrue(app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS 'Do you want to proceed?'")).firstMatch
            .waitForExistence(timeout: 15), "no screen for api")
        sleep(2)
        shot("agent")

        // the overview in the Dynamic Island, then a push and its card
        XCUIDevice.shared.press(.home)
        sleep(3)
        shot("island")
        FileManager.default.createFile(atPath: shots + "/push", contents: Data("permission".utf8))
        let banner = springboard.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS 'needs you' OR label CONTAINS 'wants to run'")).firstMatch
        if banner.waitForExistence(timeout: 20) {
            sleep(1)
            shot("banner")
            banner.press(forDuration: 1.2)
            sleep(6) // the card fetches the screen from the relay
            shot("card")
            springboard.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.04)).tap()
            sleep(1)
        }

        // the Lock Screen: the overview and what waits
        XCUIDevice.shared.perform(NSSelectorFromString("pressLockButton"))
        sleep(2)
        XCUIDevice.shared.perform(NSSelectorFromString("pressLockButton"))
        sleep(3)
        let allow = springboard.buttons["Allow"] // iOS asks once before showing Live Activities there
        if allow.waitForExistence(timeout: 3) {
            allow.tap()
            sleep(2)
        }
        shot("lock")
    }

    /// The log of a session and one turn in full, on their own: not among the README's pictures.
    func testLog() throws {
        let app = XCUIApplication()
        app.launchArguments = ["-relayURL", try XCTUnwrap(env["FLOK_RELAY"]), "-deviceToken", try XCTUnwrap(env["FLOK_DEVICE_TOKEN"]), "-open", "home:%5"]
        app.launch()
        let log = app.segmentedControls.buttons["Log"]
        XCTAssertTrue(log.waitForExistence(timeout: 15), "no log to switch to")
        log.tap()
        let row = app.buttons.matching(NSPredicate(format: "label CONTAINS 'Apple Pay works'")).firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 10), "the log never arrived")
        sleep(1)
        shot("log")
        app.swipeDown()
        sleep(1)
        shot("log-top")
        row.tap()
        XCTAssertTrue(app.buttons["Previous prompt"].waitForExistence(timeout: 5), "the turn did not open")
        sleep(1)
        shot("log-turn")
    }

    /// The reply area in its states: nothing to press, writing a long text, the full-screen
    /// editor, an agent that works, a permission.
    func testReply() throws {
        let app = XCUIApplication()
        let base = ["-relayURL", try XCTUnwrap(env["FLOK_RELAY"]), "-deviceToken", try XCTUnwrap(env["FLOK_DEVICE_TOKEN"])]
        func open(_ agent: String) {
            app.terminate()
            app.launchArguments = base + ["-open", agent]
            app.launch()
            XCTAssertTrue(app.buttons["Show the keys"].waitForExistence(timeout: 15), "no reply area for \(agent)")
            sleep(2)
        }
        open("office:%1")
        shot("reply-idle")
        app.buttons["Show the keys"].tap()
        XCTAssertTrue(app.buttons["Key Enter"].waitForExistence(timeout: 3))
        sleep(1)
        shot("reply-keys")
        app.buttons["Hide the keys"].tap()
        let field = app.descendants(matching: .any).matching(NSPredicate(format: "label == 'Reply' AND elementType IN {49, 52}")).firstMatch
        field.tap()
        XCTAssertTrue(app.buttons["Write on the full screen"].waitForExistence(timeout: 3), "no way to a new line while typing")
        sleep(1)
        shot("reply-typing")
        field.typeText("please look at the invoices of last month once more, ")
        field.typeText("compare them with what the bank says, and write down every one that differs by more than a euro; ")
        field.typeText("then tell me which of them we have to send again and to whom, before changing anything. ")
        field.typeText("Leave the ones of December alone, those are still open, and put the list in a file next to the others")
        sleep(1)
        shot("reply-long")
        app.buttons["Write on the full screen"].tap()
        XCTAssertTrue(app.buttons["Close"].waitForExistence(timeout: 5), "the editor did not open")
        let editor = app.textViews.matching(NSPredicate(format: "label == 'Reply'")).firstMatch
        editor.typeText("\nsecond line")
        sleep(1)
        shot("reply-editor")
        app.buttons["Close"].tap()
        sleep(1)
        XCTAssertTrue(((field.value as? String) ?? "").contains("second line"), "the draft did not survive the editor")
        XCTAssertTrue(app.buttons["Send"].isEnabled)
        shot("reply-closed")
        XCUIDevice.shared.orientation = .landscapeLeft
        sleep(2)
        if app.buttons["Show the reply field"].exists { app.buttons["Show the reply field"].tap() }
        sleep(1)
        shot("reply-landscape")
        XCUIDevice.shared.orientation = .portrait
        sleep(2)
        field.tap()
        XCTAssertTrue(app.buttons["Hide the keyboard"].waitForExistence(timeout: 3))
        app.buttons["paperplane.fill"].tap() // by its picture: the keyboard has a Send of its own
        XCTAssertTrue(app.buttons["Hide the keyboard"].waitForNonExistence(timeout: 3), "the keyboard stays after sending")
        field.tap()
        field.typeText("once more")
        XCTAssertTrue(app.buttons["Hide the keyboard"].exists)
        field.typeText("\n")
        XCTAssertTrue(app.buttons["Hide the keyboard"].waitForNonExistence(timeout: 3), "the keyboard stays after Return")
        sleep(1)
        shot("reply-sent")
        open("home:%5")
        for i in 1...4 { // the pulse, at different moments
            shot("reply-pulse\(i)")
            usleep(350_000)
        }
        app.buttons["Stop the agent"].tap()
        XCTAssertTrue(app.buttons["Stop (Esc)"].waitForExistence(timeout: 3), "Stop did not ask first")
        sleep(1)
        shot("reply-stop")
        open("home:%7")
        let suggestion = app.buttons["Suggested reply: yes, commit it and open a PR"]
        XCTAssertTrue(suggestion.waitForExistence(timeout: 5), "no suggestion")
        shot("reply-suggestion")
        suggestion.tap()
        XCTAssertFalse(suggestion.waitForExistence(timeout: 1), "it stays after it was taken")
        let filled = app.descendants(matching: .any).matching(NSPredicate(format: "label == 'Reply' AND elementType IN {49, 52}")).firstMatch
        XCTAssertEqual(filled.value as? String, "yes, commit it and open a PR")
        XCTAssertTrue(app.buttons["Send"].isEnabled)
        shot("reply-suggestion-taken")
        open("home:%3")
        XCTAssertFalse(app.buttons["Key Enter"].exists, "a permission has its own buttons")
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "label BEGINSWITH 'Yes, and don'")).firstMatch.exists, "the choices are not there")
        XCTAssertFalse(app.buttons["Approve"].exists, "two sets of answers")
        shot("reply-permission")
        app.buttons["No"].tap()
        XCTAssertTrue(app.staticTexts["Answered"].waitForExistence(timeout: 3), "the pick did not go out")
        open("office:%4")
        XCTAssertTrue(app.buttons["Close the list"].exists, "no list")
        shot("reply-menu")
    }

    /// Pictures an agent sent: the previews in the feed, one on the full screen, zoomed, the next.
    func testPictures() throws {
        let app = XCUIApplication()
        app.launchArguments = ["-relayURL", try XCTUnwrap(env["FLOK_RELAY"]), "-deviceToken", try XCTUnwrap(env["FLOK_DEVICE_TOKEN"]), "-open", "office:%1"]
        app.launch()
        let first = app.buttons["Picture invoices-per-month.png"]
        XCTAssertTrue(first.waitForExistence(timeout: 20), "no preview")
        XCTAssertTrue(app.buttons["Picture invoice-page.png"].waitForExistence(timeout: 10), "no second preview")
        sleep(1)
        shot("pictures-feed")
        first.tap()
        XCTAssertTrue(app.buttons["Share"].waitForExistence(timeout: 10), "the large one never came")
        sleep(1)
        shot("pictures-full")
        app.swipeLeft()
        XCTAssertTrue(app.navigationBars["invoice-page.png"].waitForExistence(timeout: 5), "no swipe to the next")
        sleep(2)
        shot("pictures-next")
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).doubleTap()
        sleep(1)
        shot("pictures-zoomed")
        app.buttons["Done"].tap()
        XCTAssertTrue(first.waitForExistence(timeout: 3))
    }

    private func shot(_ name: String) {
        let png = XCUIScreen.main.screenshot().pngRepresentation
        try? png.write(to: URL(fileURLWithPath: shots).appendingPathComponent(name + ".png"))
    }
}
