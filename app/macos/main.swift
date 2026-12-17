// Ark.app — a thin native window around the Ark server.
//
// The server binary lives at Ark.app/Contents/Resources/ark-server. It finds
// the library next to Ark.app (normally the root of the drive), prints
// "ARK_URL=..." when ready, and exits when this app quits.

import AppKit
import WebKit

/// A web view that remembers the last click, so the page can ask for a window
/// drag from its own header (the header sits where the title bar would be).
final class ArkWebView: WKWebView {
    var lastMouseDown: NSEvent?
    override func mouseDown(with event: NSEvent) {
        lastMouseDown = event
        super.mouseDown(with: event)
    }

    /// The right-click menu gains Copy Element Path, for pointing at a part of
    /// Ark when asking for a change. The page remembers what was clicked.
    override func willOpenMenu(_ menu: NSMenu, with event: NSEvent) {
        super.willOpenMenu(menu, with: event)
        menu.addItem(.separator())
        for (title, content) in [("Copy Element Path", false), ("Copy Element Path and Content", true)] {
            let item = NSMenuItem(title: title, action: #selector(copyElementPath(_:)), keyEquivalent: "")
            item.target = self
            item.tag = content ? 1 : 0
            menu.addItem(item)
        }
    }

    @objc func copyElementPath(_ sender: NSMenuItem) {
        evaluateJavaScript("window.arkInspect ? arkInspect.copyLast(\(sender.tag == 1)) : ''") { result, _ in
            guard let text = result as? String, !text.isEmpty else { return }
            NSPasteboard.general.clearContents()
            NSPasteboard.general.setString(text, forType: .string)
        }
    }
}

let selfTest = ProcessInfo.processInfo.environment["ARK_UI_SELFTEST"] != nil

final class AppDelegate: NSObject, NSApplicationDelegate, WKNavigationDelegate, WKUIDelegate, WKDownloadDelegate, NSWindowDelegate, WKScriptMessageHandler {
    var windows: [NSWindow] = []
    var webView: WKWebView! // the first window, which shows startup and errors
    var server: Process?
    var serverURL: URL?
    var logTail = ""
    var quitting = false
    let content = WKUserContentController()
    private var readerEventMonitor: Any?
    private var forwardingReaderEvent = false

    func applicationDidFinishLaunching(_ notification: Notification) {
        buildMenu()
        // Pages lay out their header around the window buttons when shown in the app.
        content.addUserScript(WKUserScript(source: "document.documentElement.classList.add('native');window.arkNative=true;", injectionTime: .atDocumentStart, forMainFrameOnly: true))
        content.add(self, name: "ark")
        readerEventMonitor = NSEvent.addLocalMonitorForEvents(matching: [.keyDown, .scrollWheel]) { [weak self] event in
            guard let self else { return event }
            return self.readerEvent(event)
        }
        webView = openWindow(nil)
        if selfTest { runSelfTest(); return }
        webView.loadHTMLString(Self.page("Starting Ark…", "Opening your offline library."), baseURL: nil)
        startServer()
    }

    func makeConfig() -> WKWebViewConfiguration {
        let c = WKWebViewConfiguration()
        c.userContentController = content
        c.preferences.setValue(true, forKey: "developerExtrasEnabled")
        c.preferences.javaScriptCanOpenWindowsAutomatically = true
        c.mediaTypesRequiringUserActionForPlayback = [] // reading aloud plays one part after another
        return c
    }

    /// openWindow makes a new Ark window, optionally loading a page.
    @discardableResult
    func openWindow(_ request: URLRequest?) -> WKWebView {
        let wv = ArkWebView(frame: .zero, configuration: makeConfig())
        wv.navigationDelegate = self
        wv.uiDelegate = self
        wv.allowsBackForwardNavigationGestures = true
        let w = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1240, height: 840),
                         styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
                         backing: .buffered, defer: false)
        w.title = "Ark"
        w.titleVisibility = .hidden
        w.titlebarAppearsTransparent = true
        let bar = NSToolbar(identifier: "ark") // an empty toolbar makes the title bar as tall as Ark's header
        bar.showsBaselineSeparator = false
        w.toolbar = bar
        w.toolbarStyle = .unified
        w.minSize = NSSize(width: 640, height: 480)
        w.contentView = wv
        w.delegate = self
        w.isReleasedWhenClosed = false
        if let last = windows.last {
            w.setFrame(last.frame, display: false)
            w.setFrameTopLeftPoint(w.cascadeTopLeft(from: NSPoint(x: last.frame.minX, y: last.frame.maxY)))
        } else {
            w.center()
            w.setFrameAutosaveName("ArkMain")
        }
        windows.append(w)
        if let r = request { wv.load(r) }
        if !selfTest { w.makeKeyAndOrderFront(nil) }
        return wv
    }

    /// current is the web view of the window being used.
    var current: WKWebView? { (NSApp.keyWindow ?? NSApp.mainWindow ?? windows.first)?.contentView as? WKWebView }

    func windowWillClose(_ n: Notification) { windows.removeAll { $0 === n.object as? NSWindow } }
    func windowDidEnterFullScreen(_ n: Notification) { setFullScreenClass(n.object as? NSWindow) }
    func windowDidExitFullScreen(_ n: Notification) { setFullScreenClass(n.object as? NSWindow) }
    func setFullScreenClass(_ w: NSWindow?) {
        guard let w, let wv = w.contentView as? WKWebView else { return }
        let on = w.styleMask.contains(.fullScreen)
        wv.evaluateJavaScript("document.documentElement.classList.toggle('fullscreen', \(on))")
    }

    // Messages from the Ark interface.
    func userContentController(_ c: WKUserContentController, didReceive message: WKScriptMessage) {
        guard let wv = message.webView, let w = wv.window else { return }
        if message.frameInfo.isMainFrame, let body = message.body as? [String: Any],
           let print = body["print"] as? [String: Any] {
            let info = NSPrintInfo.shared.copy() as! NSPrintInfo
            info.paperSize = print["paper"] as? String == "A4" ? NSSize(width: 595.28, height: 841.89) : NSSize(width: 612, height: 792)
            info.orientation = print["landscape"] as? Bool == true ? .landscape : .portrait
            let margin = CGFloat(min(25, max(10, print["margin"] as? Int ?? 15))) * 72 / 25.4
            info.leftMargin = margin
            info.rightMargin = margin
            info.topMargin = margin
            info.bottomMargin = margin
            let operation = wv.printOperation(with: info)
            operation.view?.frame = NSRect(origin: .zero, size: info.paperSize)
            // WKWebView prepares its page range asynchronously. Keep the
            // print document in place until the sheet finishes or is cancelled.
            operation.canSpawnSeparateThread = true
            operation.runModal(for: w, delegate: self, didRun: #selector(printFinished(_:success:context:)),
                               contextInfo: Unmanaged.passRetained(wv).toOpaque())
            return
        }
        guard let kind = message.body as? String else { return }
        switch kind {
        case "drag":
            if let e = (wv as? ArkWebView)?.lastMouseDown, NSEvent.pressedMouseButtons & 1 == 1 { w.performDrag(with: e) }
        case "zoom":
            switch UserDefaults.standard.string(forKey: "AppleActionOnDoubleClick") ?? "Maximize" {
            case "Minimize": w.miniaturize(nil)
            case "None": break
            default: w.zoom(nil)
            }
        case "printUnits":
            guard message.frameInfo.isMainFrame, let url = wv.url, let serverURL,
                  url.host == serverURL.host, url.port == serverURL.port,
                  url.fragment?.hasPrefix("/calculators?") == true else { return }
            let operation = wv.printOperation(with: .shared)
            operation.runModal(for: w, delegate: nil, didRun: nil, contextInfo: nil)
        case "printParts":
            guard message.frameInfo.isMainFrame, let url = wv.url, let server = serverURL,
                  url.scheme == server.scheme, url.host == server.host, url.port == server.port,
                  url.path == "/", url.fragment == "/parts?sheet=1" else { return }
            let info = NSPrintInfo.shared.copy() as! NSPrintInfo
            info.scalingFactor = 1
            info.orientation = .portrait
            info.leftMargin = 36
            info.rightMargin = 36
            info.topMargin = 36
            info.bottomMargin = 40
            wv.printOperation(with: info).runModal(for: w, delegate: nil, didRun: nil, contextInfo: nil)
        case "newWindow":
            newWindow(nil)
        case "print":
            guard message.frameInfo.isMainFrame, let url = wv.url, let server = serverURL,
                  url.scheme == server.scheme, url.host == server.host, url.port == server.port,
                  url.path == "/", let route = url.fragment?.split(separator: "?").first,
                  route == "/radio" || route == "/weather-radio" else { break }
            let operation = wv.printOperation(with: NSPrintInfo.shared)
            operation.runModal(for: w, delegate: nil, didRun: nil, contextInfo: nil)
        default:
            break
        }
    }

    @objc func printFinished(_ operation: NSPrintOperation, success: Bool, context: UnsafeMutableRawPointer?) {
        guard let context else { return }
        let view = Unmanaged<WKWebView>.fromOpaque(context).takeRetainedValue()
        view.evaluateJavaScript("window.dispatchEvent(new Event('ark-print-done'))")
    }

    /// shellURL opens library pages inside Ark's reader, so a new window has
    /// Ark's header and controls rather than a bare page.
    func shellURL(_ url: URL) -> URL {
        guard url.path.hasPrefix("/kiwix/") || url.path.hasPrefix("/files/"), var c = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return url }
        var target = url.path
        if let q = url.query { target += "?" + q }
        c.path = "/"
        c.query = nil
        var safe = CharacterSet.alphanumerics
        safe.insert(charactersIn: "-._~")
        c.percentEncodedFragment = "/read?u=" + (target.addingPercentEncoding(withAllowedCharacters: safe) ?? target)
        return c.url ?? url
    }

    func runSelfTest() {
        // Checks the window without a server or a visible window: ARK_UI_SELFTEST=1
        var failures: [String] = []
        let w = windows[0]
        w.layoutIfNeeded()
        let frame = w.contentView!.superview!
        let h = w.frame.height
        for y in [10.0, 26.0, 45.0] {
            var v = frame.hitTest(NSPoint(x: 500, y: h - y))
            var inPage = false
            while let x = v { if x === webView { inPage = true }; v = x.superview }
            if !inPage { failures.append("header at \(Int(y))pt doesn't reach the page") }
        }
        if let b = w.standardWindowButton(.closeButton) {
            let mid = h - b.convert(b.bounds, to: nil).midY
            if abs(mid - 26) > 3 { failures.append("window buttons are centered at \(Int(mid))pt, not 26pt") }
        }
        webView.loadHTMLString("<html><body>test</body></html>", baseURL: URL(string: "http://127.0.0.1:9/"))
        DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) {
            self.webView.evaluateJavaScript("[document.documentElement.classList.contains('native'), window.open('http://127.0.0.1:9/kiwix/content/a_b/Some_Page', '_blank') === null]") { r, _ in
                if (r as? [Bool])?.first != true { failures.append("the page wasn't told it is in the app") }
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.8) {
                    if self.windows.count != 2 { failures.append("expected 2 windows, found \(self.windows.count)") }
                    if self.windows.first?.contentView !== self.webView { failures.append("the first window lost its page") }
                    let opened = (self.windows.last?.contentView as? WKWebView)?.url?.absoluteString ?? self.lastOpened
                    if !opened.contains("#/read?u=%2Fkiwix%2Fcontent%2Fa_b%2FSome_Page") { failures.append("new window opened \(opened)") }
                    print(failures.isEmpty ? "SELFTEST PASS" : "SELFTEST FAIL: " + failures.joined(separator: "; "))
                    exit(failures.isEmpty ? 0 : 1)
                }
            }
        }
    }
    var lastOpened = ""

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }

    func applicationWillTerminate(_ notification: Notification) {
        if let monitor = readerEventMonitor { NSEvent.removeMonitor(monitor) }
        quitting = true
        server?.terminate()
    }

    // MARK: server

    func startServer() {
        guard let exe = Bundle.main.url(forResource: "ark-server", withExtension: nil) else {
            showError("The Ark server is missing from the app bundle.")
            return
        }
        let p = Process()
        p.executableURL = exe
        p.arguments = ["--no-browser", "--port", "7878"]
        let out = Pipe()
        p.standardOutput = out
        p.standardError = out
        out.fileHandleForReading.readabilityHandler = { [weak self] h in
            let data = h.availableData
            guard !data.isEmpty, let s = String(data: data, encoding: .utf8) else { return }
            DispatchQueue.main.async { self?.handleOutput(s) }
        }
        p.terminationHandler = { [weak self] proc in
            DispatchQueue.main.async {
                guard let self else { return }
                if proc.terminationReason == .exit && proc.terminationStatus == 0 {
                    NSApp.terminate(nil) // handed over to the landed copy
                } else if !self.quitting {
                    self.showError("The Ark server stopped (code \(proc.terminationStatus)).\n\n\(self.logTail)")
                }
            }
        }
        do {
            try p.run()
            server = p
        } catch {
            showError("Couldn't start the Ark server: \(error.localizedDescription)")
        }
    }

    func handleOutput(_ s: String) {
        logTail = String((logTail + s).suffix(2000))
        guard serverURL == nil else { return }
        for line in s.split(separator: "\n") where line.hasPrefix("ARK_URL=") {
            if let url = URL(string: String(line.dropFirst("ARK_URL=".count))) {
                serverURL = url
                for w in windows { (w.contentView as? WKWebView)?.load(URLRequest(url: url)) }
            }
        }
    }

    func showError(_ msg: String) {
        webView.loadHTMLString(Self.page("Something went wrong", msg), baseURL: nil)
    }

    static func page(_ title: String, _ body: String) -> String {
        let esc = body.replacingOccurrences(of: "&", with: "&amp;").replacingOccurrences(of: "<", with: "&lt;")
        return """
        <html><body style="font-family:-apple-system;display:grid;place-items:center;height:90vh;color:#555;background:#f6f5f1">
        <div style="max-width:560px;text-align:center"><h2 style="color:#2f6b4f">\(title)</h2>
        <pre style="white-space:pre-wrap;text-align:left;font-size:12px">\(esc)</pre></div></body></html>
        """
    }

    func isLocal(_ url: URL?) -> Bool {
        guard let url else { return false }
        return url.host == "127.0.0.1" || url.host == "localhost" || url.scheme == "about" || url.scheme == "data" || url.scheme == "blob"
    }

    // MARK: navigation

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        if action.shouldPerformDownload {
            decisionHandler(.download)
            return
        }
        // Links to the real internet open in the user's browser.
        if let url = action.request.url, !isLocal(url), action.navigationType == .linkActivated {
            NSWorkspace.shared.open(url)
            decisionHandler(.cancel)
            return
        }
        decisionHandler(.allow)
    }

    func webView(_ webView: WKWebView, decidePolicyFor response: WKNavigationResponse, decisionHandler: @escaping (WKNavigationResponsePolicy) -> Void) {
        decisionHandler(response.canShowMIMEType ? .allow : .download)
    }

    func webView(_ webView: WKWebView, navigationAction: WKNavigationAction, didBecome download: WKDownload) { download.delegate = self }
    func webView(_ webView: WKWebView, navigationResponse: WKNavigationResponse, didBecome download: WKDownload) { download.delegate = self }

    func download(_ download: WKDownload, decideDestinationUsing response: URLResponse, suggestedFilename: String, completionHandler: @escaping (URL?) -> Void) {
        let panel = NSSavePanel()
        panel.nameFieldStringValue = suggestedFilename
        panel.directoryURL = FileManager.default.urls(for: .downloadsDirectory, in: .userDomainMask).first
        guard let w = download.webView?.window ?? windows.first else { return completionHandler(nil) }
        panel.beginSheetModal(for: w) { r in completionHandler(r == .OK ? panel.url : nil) }
    }

    // target=_blank and window.open: Ark pages open in a new Ark window, web links in the browser.
    func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration, for action: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? {
        guard let url = action.request.url else { return nil }
        if isLocal(url) && url.scheme?.hasPrefix("http") == true {
            let target = shellURL(url)
            lastOpened = target.absoluteString
            openWindow(URLRequest(url: target))
        } else if !isLocal(url) {
            NSWorkspace.shared.open(url)
        }
        return nil
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) { setFullScreenClass(webView.window) }

    // <input type="file"> (attaching photos to questions).
    func webView(_ webView: WKWebView, runOpenPanelWith parameters: WKOpenPanelParameters, initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping ([URL]?) -> Void) {
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = parameters.allowsMultipleSelection
        panel.canChooseDirectories = false
        guard let w = webView.window else { return completionHandler(nil) }
        panel.beginSheetModal(for: w) { r in completionHandler(r == .OK ? panel.urls : nil) }
    }

    // Dictation: Ark's own pages may use the microphone. macOS still asks the
    // person once, with the reason given in Info.plist.
    @available(macOS 12.0, *)
    func webView(_ webView: WKWebView, requestMediaCapturePermissionFor origin: WKSecurityOrigin, initiatedByFrame frame: WKFrameInfo, type: WKMediaCaptureType, decisionHandler: @escaping (WKPermissionDecision) -> Void) {
        let ours = ["127.0.0.1", "localhost", "::1"].contains(origin.host)
        decisionHandler(ours && type == .microphone ? .grant : .deny)
    }

    func webView(_ webView: WKWebView, runJavaScriptAlertPanelWithMessage message: String, initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping () -> Void) {
        let a = NSAlert()
        a.messageText = message
        guard let w = webView.window else { return completionHandler() }
        a.beginSheetModal(for: w) { _ in completionHandler() }
    }

    func webView(_ webView: WKWebView, runJavaScriptConfirmPanelWithMessage message: String, initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping (Bool) -> Void) {
        let a = NSAlert()
        a.messageText = message
        a.addButton(withTitle: "OK")
        a.addButton(withTitle: "Cancel")
        guard let w = webView.window else { return completionHandler(false) }
        a.beginSheetModal(for: w) { r in completionHandler(r == .alertFirstButtonReturn) }
    }

    // MARK: menu actions

    @objc func newWindow(_ sender: Any?) {
        guard let u = serverURL else { return }
        var target = u
        if let page = current?.url, isLocal(page), page.scheme?.hasPrefix("http") == true { target = page } // a second view of the same page
        openWindow(URLRequest(url: target))
    }
    // Find on page is drawn by the page itself, so it works inside articles too.
    @objc func findOpen(_ sender: Any?) { current?.evaluateJavaScript("window.arkFind && arkFind.open()") }
    @objc func findNext(_ sender: Any?) { current?.evaluateJavaScript("window.arkFind && arkFind.next()") }
    @objc func findPrevious(_ sender: Any?) { current?.evaluateJavaScript("window.arkFind && arkFind.previous()") }
    @objc func reload(_ sender: Any?) { current?.reload() }
    @objc func goBack(_ sender: Any?) { current?.goBack() }
    @objc func goForward(_ sender: Any?) { current?.goForward() }
    @objc func goHome(_ sender: Any?) { if let u = serverURL { current?.load(URLRequest(url: u)) } }
    @objc func openInBrowser(_ sender: Any?) {
        if let u = current?.url, isLocal(u), u.scheme?.hasPrefix("http") == true { NSWorkspace.shared.open(u) }
        else if let u = serverURL { NSWorkspace.shared.open(u) }
    }
    // A focused PDF or sandboxed frame can consume input before the reader
    // sees it. Give the reader first chance at its shortcuts and Control-scroll.
    private func readerEvent(_ event: NSEvent) -> NSEvent? {
        guard !forwardingReaderEvent, let view = event.window?.contentView as? ArkWebView,
              view.url?.fragment?.hasPrefix("/read?") == true else { return event }
        let modifiers = event.modifierFlags
        let script: String
        if event.type == .scrollWheel {
            guard modifiers.contains(.control), event.scrollingDeltaY != 0 else { return event }
            let point = view.convert(event.locationInWindow, from: nil)
            let x = point.x / view.pageZoom
            let y = (view.isFlipped ? point.y : view.bounds.height - point.y) / view.pageZoom
            let delta = -event.scrollingDeltaY * (event.hasPreciseScrollingDeltas ? 1 : 16)
            script = "arkReaderZoom.wheel(\(delta), \(x), \(y))"
        } else {
            guard (modifiers.contains(.control) || modifiers.contains(.command)), !modifiers.contains(.option),
                  let key = event.charactersIgnoringModifiers,
                  let step = ["+": 1, "=": 1, "-": -1, "0": 0][key] else { return event }
            script = "arkReaderZoom.change(\(step))"
        }
        view.evaluateJavaScript(script) { [weak self, weak view] result, _ in
            guard let self, view?.window == event.window, (result as? Bool) != true else { return }
            self.forwardingReaderEvent = true
            NSApp.sendEvent(event)
            self.forwardingReaderEvent = false
        }
        return nil
    }

    private func zoom(_ step: Int) {
        guard let view = current else { return }
        view.evaluateJavaScript("typeof arkReaderZoom !== 'undefined' && arkReaderZoom.change(\(step))") { result, _ in
            guard (result as? Bool) != true else { return }
            view.pageZoom = step == 0 ? 1 : max(0.5, min(3, view.pageZoom + Double(step) * 0.1))
        }
    }
    @objc func zoomIn(_ sender: Any?) { zoom(1) }
    @objc func zoomOut(_ sender: Any?) { zoom(-1) }
    @objc func zoomReset(_ sender: Any?) { zoom(0) }

    func buildMenu() {
        let main = NSMenu()
        func add(_ title: String, _ items: [NSMenuItem]) {
            let m = NSMenu(title: title)
            items.forEach { m.addItem($0) }
            let it = NSMenuItem()
            it.submenu = m
            main.addItem(it)
        }
        func item(_ t: String, _ a: Selector?, _ k: String, _ mods: NSEvent.ModifierFlags = .command) -> NSMenuItem {
            let i = NSMenuItem(title: t, action: a, keyEquivalent: k)
            i.keyEquivalentModifierMask = mods
            return i
        }
        add("Ark", [
            item("About Ark", #selector(NSApplication.orderFrontStandardAboutPanel(_:)), ""),
            .separator(),
            item("Hide Ark", #selector(NSApplication.hide(_:)), "h"),
            item("Quit Ark", #selector(NSApplication.terminate(_:)), "q"),
        ])
        add("File", [
            item("New Window", #selector(newWindow(_:)), "n"),
            item("Close Window", #selector(NSWindow.performClose(_:)), "w"),
        ])
        add("Edit", [
            item("Undo", Selector(("undo:")), "z"),
            item("Redo", Selector(("redo:")), "Z"),
            .separator(),
            item("Cut", #selector(NSText.cut(_:)), "x"),
            item("Copy", #selector(NSText.copy(_:)), "c"),
            item("Paste", #selector(NSText.paste(_:)), "v"),
            item("Select All", #selector(NSText.selectAll(_:)), "a"),
            .separator(),
            item("Find…", #selector(findOpen(_:)), "f"),
            item("Find Next", #selector(findNext(_:)), "g"),
            item("Find Previous", #selector(findPrevious(_:)), "G"),
        ])
        add("View", [
            item("Home", #selector(goHome(_:)), "H", [.command, .shift]),
            item("Back", #selector(goBack(_:)), "["),
            item("Forward", #selector(goForward(_:)), "]"),
            item("Reload", #selector(reload(_:)), "r"),
            .separator(),
            item("Zoom In", #selector(zoomIn(_:)), "+"),
            item("Zoom Out", #selector(zoomOut(_:)), "-"),
            item("Actual Size", #selector(zoomReset(_:)), "0"),
            .separator(),
            item("Open in Web Browser", #selector(openInBrowser(_:)), "b"),
        ])
        add("Window", [
            item("Minimize", #selector(NSWindow.performMiniaturize(_:)), "m"),
            item("Zoom", #selector(NSWindow.performZoom(_:)), ""),
            .separator(),
            item("Bring All to Front", #selector(NSApplication.arrangeInFront(_:)), ""),
        ])
        NSApp.mainMenu = main
    }
}

let app = NSApplication.shared
let delegate = AppDelegate()
app.delegate = delegate
app.setActivationPolicy(selfTest ? .prohibited : .regular)
if !selfTest { app.activate(ignoringOtherApps: true) }
app.run()
