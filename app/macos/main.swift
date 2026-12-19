// Ark.app — a thin native window around the Ark server.
//
// The server binary lives at Ark.app/Contents/Resources/ark-server. It finds
// the library next to Ark.app (normally the root of the drive), prints
// "ARK_URL=..." when ready, and exits when this app quits.

import AppKit
import WebKit

/// A web view that remembers the last click, so the page can ask for a window
/// drag from its own header.
final class ArkWebView: WKWebView {
    var group: TabGroup?
    var pageAppearance: NSAppearance?
    var titleObservation: NSKeyValueObservation?
    var favicon: NSImage?
    var profilePreview: ArkWindow.Profile?
    var caption: String {
        guard let title, !title.isEmpty else { return "Ark" }
        return title
    }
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
        let annotate = NSMenuItem(title: "Annotate Element…", action: #selector(annotateElement), keyEquivalent: "")
        annotate.target = self
        menu.addItem(annotate)
        for (title, content) in [("Copy Element Path", false), ("Copy Element Path and Content", true)] {
            let item = NSMenuItem(title: title, action: #selector(copyElementPath(_:)), keyEquivalent: "")
            item.target = self
            item.tag = content ? 1 : 0
            menu.addItem(item)
        }
    }

    @objc func annotateElement() {
        evaluateJavaScript("window.arkInspect?.annotateLast()")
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

final class AppDelegate: NSObject, NSApplicationDelegate, WKNavigationDelegate, WKUIDelegate, WKDownloadDelegate, NSWindowDelegate, WKScriptMessageHandler, WKScriptMessageHandlerWithReply {
    var windows: [ArkWindow] = []
    var server: Process?
    var serverURL: URL?
    private var pendingAddresses: [URL] = []
    var logTail = ""
    var quitting = false
    private var readerEventMonitor: Any?
    private var forwardingReaderEvent = false

    func applicationDidFinishLaunching(_ notification: Notification) {
        NSWindow.allowsAutomaticWindowTabbing = false
        buildMenu()
        readerEventMonitor = NSEvent.addLocalMonitorForEvents(matching: [.keyDown, .scrollWheel]) { [weak self] event in
            guard let self else { return event }
            return self.readerEvent(event)
        }
        let webView = openWindow(nil)
        if selfTest { runSelfTest(); return }
        webView.loadHTMLString(Self.page("Starting Ark…", "Opening your offline library."), baseURL: nil)
        startServer()
    }

    // Launch Services can deliver links before either the window or the server
    // exists. Pass them as data to the same parser used for pasted addresses.
    func application(_ application: NSApplication, open urls: [URL]) {
        for url in urls where url.scheme?.lowercased() == "ark" {
            if serverURL == nil { pendingAddresses.append(url) }
            else { openAddress(url, from: current) }
        }
    }

    static func addressURL(_ address: URL, server: URL) -> URL? {
        guard address.scheme?.lowercased() == "ark",
              let encoded = address.absoluteString.addingPercentEncoding(withAllowedCharacters: .alphanumerics),
              var target = URLComponents(url: server, resolvingAgainstBaseURL: false) else { return nil }
        target.percentEncodedFragment = "/open?uri=" + encoded
        return target.url
    }

    func openAddress(_ address: URL, from source: ArkWebView?) {
        guard let serverURL, let target = Self.addressURL(address, server: serverURL) else { return }
        if let w = source?.window as? ArkWindow {
            addTab(in: w, from: source, url: target, group: source?.group)
            if !selfTest { w.makeKeyAndOrderFront(nil) }
        } else {
            openWindow(target)
        }
    }

    func makeConfig(profile: String, incognito: Bool) -> WKWebViewConfiguration {
        let c = WKWebViewConfiguration()
        let content = WKUserContentController()
        if incognito { c.websiteDataStore = .nonPersistent() }
        installPageScript(on: content, profile: profile, incognito: incognito)
        content.add(self, name: "ark")
        content.addScriptMessageHandler(self, contentWorld: .page, name: "arkProfile")
        c.userContentController = content
        c.preferences.setValue(true, forKey: "developerExtrasEnabled")
        c.preferences.javaScriptCanOpenWindowsAutomatically = true
        c.mediaTypesRequiringUserActionForPlayback = [] // reading aloud plays one part after another
        return c
    }

    private func installPageScript(on content: WKUserContentController, profile: String, incognito: Bool) {
        var script = "document.documentElement.classList.add('native','tabbed');window.arkNative=true;window.arkTabs=true;window.arkWindowControls=true;"
        if incognito { script += "window.arkIncognito=true;" }
        if let serverURL, let json = try? JSONEncoder().encode([serverURL.absoluteString, profile]) {
            script += """
            const [arkServer, arkProfile] = \(String(decoding: json, as: UTF8.self));
            if (location.origin === new URL(arkServer).origin && location.pathname === '/')
                sessionStorage.setItem('ark.profile', arkProfile);
            """
        }
        content.removeAllUserScripts()
        content.addUserScript(WKUserScript(source: script, injectionTime: .atDocumentStart, forMainFrameOnly: true))
    }

    private func installPageScript(for page: ArkWebView, in window: ArkWindow) {
        installPageScript(on: page.configuration.userContentController, profile: window.profile.id,
                          incognito: !page.configuration.websiteDataStore.isPersistent)
    }

    @discardableResult
    func openWindow(_ url: URL?, from source: ArkWebView? = nil) -> ArkWebView {
        let window = makeWindow(profile: (source?.window as? ArkWindow)?.profile ?? .init())
        let page = addTab(in: window, from: source, url: url)
        if !selfTest { window.makeKeyAndOrderFront(nil) }
        return page
    }

    @discardableResult
    func addTab(in w: ArkWindow, from source: ArkWebView?, url: URL? = nil, group: TabGroup? = nil, foreground: Bool = true, at index: Int? = nil) -> ArkWebView {
        // Links opened from an incognito page stay private. A fresh Command-T
        // (no target URL) always starts a normal tab.
        var target = url ?? serverURL
        if let url, url.path == "/", source?.configuration.websiteDataStore.isPersistent == false,
           var components = URLComponents(url: url, resolvingAgainstBaseURL: false) {
            components.query = "incognito=1"
            target = components.url
        }
        let page = ArkWebView(frame: .zero, configuration: makeConfig(profile: w.profile.id, incognito: target?.query == "incognito=1"))
        page.navigationDelegate = self
        page.uiDelegate = self
        page.allowsBackForwardNavigationGestures = true
        page.titleObservation = page.observe(\.title) { page, _ in
            guard let window = page.window as? ArkWindow else { return }
            if window.selected === page { window.title = page.caption }
            window.strip.updateTitle(page)
        }
        w.insert(page, at: index ?? w.end(of: group), group: group, foreground: foreground)
        if let target { page.load(URLRequest(url: target)) }
        return page
    }

    func makeWindow(profile: ArkWindow.Profile = .init()) -> ArkWindow {
        let w = ArkWindow(owner: self)
        w.profile = profile
        if let last = windows.last {
            w.setFrame(last.frame, display: false)
            w.setFrameTopLeftPoint(w.cascadeTopLeft(from: NSPoint(x: last.frame.minX, y: last.frame.maxY)))
        } else {
            w.center()
            if !selfTest { w.setFrameAutosaveName("ArkMain") }
        }
        windows.append(w)
        return w
    }

    var active: ArkWindow? { (NSApp.keyWindow as? ArkWindow) ?? (NSApp.mainWindow as? ArkWindow) ?? windows.first }
    var current: ArkWebView? { active?.selected }

    func windowWillClose(_ n: Notification) { windows.removeAll { $0 === n.object as? ArkWindow } }
    func windowDidEnterFullScreen(_ n: Notification) { (n.object as? ArkWindow)?.strip.needsLayout = true }
    func windowDidExitFullScreen(_ n: Notification) { (n.object as? ArkWindow)?.strip.needsLayout = true }

    private func isArkShell(_ url: URL?) -> Bool {
        guard let url, let serverURL else { return false }
        return url.path == "/" && url.scheme == serverURL.scheme && url.host == serverURL.host && url.port == serverURL.port
    }

    func userContentController(_ c: WKUserContentController, didReceive message: WKScriptMessage,
                               replyHandler: @escaping (Any?, String?) -> Void) {
        guard message.frameInfo.isMainFrame, isArkShell(message.frameInfo.request.url),
              let window = message.webView?.window as? ArkWindow, let serverURL,
              let body = message.body as? [String: Any], let id = body["id"] as? String,
              id == "default" || id.range(of: "^p[0-9a-f]+$", options: .regularExpression) != nil else {
            replyHandler("Couldn’t switch profiles.", nil)
            return
        }
        let recover = id == "default" && body["recover"] as? Bool == true
        Task { @MainActor in
            guard body["from"] as? String == window.profile.id else { replyHandler("", nil); return }
            replyHandler(await switchWindowProfile(window, to: id, server: serverURL, recover: recover), nil)
        }
    }

    private func switchWindowProfile(_ window: ArkWindow, to id: String, server: URL, recover: Bool) async -> String {
        if window.isSwitchingProfile { return "This window is already switching profiles." }
        if id == window.profile.id { return "" }
        window.isSwitchingProfile = true
        let tabs = window.tabs
        var switched = false
        defer {
            window.isSwitchingProfile = false
            if !switched { for tab in tabs { tab.evaluateJavaScript("window.arkCancelProfileSwitch?.()") } }
        }
        if !recover {
            for tab in tabs where isArkShell(tab.url) {
                do {
                    let error = try await tab.callAsyncJavaScript("""
                        if (!window.arkPrepareProfileSwitch) return "Wait for every tab in this window to load, then try again.";
                        try { await window.arkPrepareProfileSwitch(); return ""; }
                        catch (error) { return error.message; }
                        """, arguments: [:], in: nil, contentWorld: .page) as? String
                    guard let error else { return "Couldn’t save the open tabs. Try again." }
                    if !error.isEmpty { return error }
                } catch {
                    return "Couldn’t save the open tabs. Wait for them to finish loading, then try again."
                }
            }
        }
        guard windows.contains(window), Set(window.tabs) == Set(tabs) else { return "Tabs changed while switching. Try again." }
        window.profile = .init(id: id)
        window.strip.updateControls()
        for tab in tabs {
            installPageScript(for: tab, in: window)
            let path = tab.configuration.websiteDataStore.isPersistent ? "#/documents" : "?incognito=1#/documents"
            let url = URL(string: path, relativeTo: server)!.absoluteURL
            // Navigating only to a new fragment keeps the old document alive.
            if isArkShell(tab.url), (try? await tab.callAsyncJavaScript("""
                const next = new URL(target);
                if (location.origin !== next.origin || location.pathname !== next.pathname) return false;
                sessionStorage.setItem('ark.profile', profile);
                const replace = typeof nativeReplace === 'function' ? nativeReplace : history.replaceState.bind(history);
                replace(null, '', target);
                setTimeout(() => location.reload(), 0);
                return true;
                """, arguments: ["profile": id, "target": url.absoluteString], in: nil, contentWorld: .page)) as? Bool == true {
                continue
            }
            tab.load(URLRequest(url: url))
        }
        switched = true
        return ""
    }

    // Messages from the Ark interface.
    func userContentController(_ c: WKUserContentController, didReceive message: WKScriptMessage) {
        guard let wv = message.webView as? ArkWebView, let w = wv.window as? ArkWindow else { return }
        if message.frameInfo.isMainFrame, let body = message.body as? [String: Any],
           let serverURL, isArkShell(message.frameInfo.request.url) {
            func color(_ key: String) -> NSColor? {
                guard let hex = body[key] as? String, hex.utf8.count == 7, hex.hasPrefix("#"),
                      let rgb = UInt32(hex.dropFirst(), radix: 16), rgb <= 0xffffff else { return nil }
                return NSColor(srgbRed: CGFloat((rgb >> 16) & 0xff) / 255,
                               green: CGFloat((rgb >> 8) & 0xff) / 255,
                               blue: CGFloat(rgb & 0xff) / 255, alpha: 1)
            }
            if body["profileID"] as? String == w.profile.id, body["profilePreview"] as? Bool == true {
                wv.profilePreview = nil
                if let fill = color("profileColor") {
                    var preview = w.profile
                    preview.color = fill
                    preview.bindingLight = color("bindingLight")
                    preview.bindingDark = color("bindingDark")
                    preview.darkInk = body["profileDarkInk"] as? Bool == true
                    wv.profilePreview = preview
                }
                if w.selected === wv { w.strip.updateControls() }
                return
            }
            if body["profileID"] as? String == w.profile.id, let name = body["profileName"] as? String {
                w.profile.name = name
                w.profile.color = color("profileColor")
                w.profile.multiple = body["multipleProfiles"] as? Bool == true
                w.profile.bindingLight = color("bindingLight")
                w.profile.bindingDark = color("bindingDark")
                w.profile.darkInk = body["profileDarkInk"] as? Bool == true
                w.profile.hideOutline = body["profileHideOutline"] as? Bool == true
                w.profile.tile = nil
                if let encoded = body["profileTile"] as? String, !encoded.isEmpty, encoded.count < 16384,
                   let data = Data(base64Encoded: encoded), let tile = NSImage(data: data) {
                    tile.size = NSSize(width: 32, height: 32)
                    w.profile.tile = NSColor(patternImage: tile)
                }
                w.strip.updateControls()
                if body["profileSaved"] as? Bool == true {
                    for other in windows where other.profile.id == w.profile.id {
                        for page in other.tabs where page !== wv && isArkShell(page.url) {
                            page.evaluateJavaScript("void window.arkRefreshProfile?.()")
                        }
                    }
                }
            }
            if let encoded = body["favicon"] as? String, encoded.count < 16384,
               let data = Data(base64Encoded: encoded), let icon = NSImage(data: data) {
                icon.size = NSSize(width: 16, height: 16)
                wv.favicon = icon
                w.strip.updateTitle(wv)
                return
            }
            if let dark = body["dark"] as? Bool {
                wv.pageAppearance = NSAppearance(named: dark ? .darkAqua : .aqua)
                if w.selected === wv { w.strip.appearance = wv.pageAppearance }
            }
            if let href = body["tab"] as? String, let url = URL(string: href, relativeTo: serverURL)?.absoluteURL,
               url.scheme == serverURL.scheme, url.host == serverURL.host, url.port == serverURL.port,
               url.path == "/", url.fragment?.hasPrefix("/") == true {
                addTab(in: w, from: wv, url: url, group: wv.group, foreground: body["foreground"] as? Bool == true)
                return
            }
        }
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
            if let e = wv.lastMouseDown, NSEvent.pressedMouseButtons & 1 == 1 { w.performDrag(with: e) }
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

    func webView(_ webView: WKWebView, didCommit navigation: WKNavigation!) {
        guard let page = webView as? ArkWebView, page.profilePreview != nil else { return }
        page.profilePreview = nil
        if let w = page.window as? ArkWindow, w.selected === page { w.strip.updateControls() }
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
        let server = URL(string: "http://127.0.0.1:9/")!
        let address = URL(string: "ark://read/books/A%20B?query=x%3D1%26y%3D2#First")!
        let target = Self.addressURL(address, server: server)
        if target?.host != server.host || target?.port != server.port || target?.path != "/" || target?.query != nil ||
            target?.fragment?.removingPercentEncoding != "/open?uri=" + address.absoluteString ||
            Self.addressURL(server, server: server) != nil {
            failures.append("Ark address failed to round trip through the local shell")
        }
        let w = windows[0]
        let webView = w.selected!
        w.layoutIfNeeded()
        let frame = w.contentView!.superview!
        let h = w.frame.height
        for y in [10.0, 26.0, 45.0] {
            var v = frame.hitTest(NSPoint(x: 500, y: h - TabStrip.height - y))
            var inPage = false
            while let x = v { if x === webView { inPage = true }; v = x.superview }
            if !inPage { failures.append("header at \(Int(y))pt doesn't reach the page") }
        }
        if let b = w.standardWindowButton(.closeButton) {
            let mid = h - b.convert(b.bounds, to: nil).midY
            if abs(mid - 20) > 3 { failures.append("window buttons are centered at \(Int(mid))pt, not 20pt") }
        }
        w.profile.name = "Default"
        w.strip.updateControls()
        func titleButton(_ x: CGFloat) -> NSButton? {
            frame.hitTest(NSPoint(x: x, y: h - 20)) as? NSButton
        }
        w.layoutIfNeeded()
        if titleButton(95)?.toolTip != "Ark Home" || titleButton(150) == nil ||
            titleButton(150) !== titleButton(200) || titleButton(w.frame.width - 24) != nil {
            failures.append("expected Ark Home before the first tab and drag space on the right")
        }
        w.profile.multiple = true
        w.strip.updateControls()
        w.layoutIfNeeded()
        if titleButton(95)?.toolTip != "Switch profile · Default" || titleButton(95) !== titleButton(136) ||
            titleButton(190) == nil || titleButton(190) === titleButton(95) {
            failures.append("the profile initial and name should switch profiles before the first tab")
        }
        webView.loadHTMLString("<title>Original</title><input>", baseURL: URL(string: "http://127.0.0.1:9/"))
        DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) {
            webView.evaluateJavaScript("""
                document.querySelector('input').value = 'draft';
                window.open('http://127.0.0.1:9/kiwix/content/a_b/Some_Page', '_blank');
                window.arkTabs && document.documentElement.classList.contains('native')
                """) { r, _ in
                if r as? Bool != true { failures.append("the page wasn't told it is in the app") }
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.8) {
                    if self.windows.count != 2 { failures.append("expected 2 windows, found \(self.windows.count)") }
                    if self.windows.first?.selected !== webView { failures.append("the first window lost its page") }
                    let opened = self.windows.last?.selected?.url?.absoluteString ?? self.lastOpened
                    if !opened.contains("#/read?u=%2Fkiwix%2Fcontent%2Fa_b%2FSome_Page") { failures.append("new window opened \(opened)") }
                    failures += self.testTabs(w, webView)
                    webView.evaluateJavaScript("document.querySelector('input').value") { value, _ in
                        if value as? String != "draft" { failures.append("moving a tab lost its draft") }
                        self.application(NSApp, open: [server, address])
                        if self.pendingAddresses != [address] { failures.append("startup lost an Ark address") }
                        self.handleOutput("ARK_URL=\(server.absoluteString)\n")
                        if !self.pendingAddresses.isEmpty { failures.append("startup left a link queued") }
                        let count = w.tabs.count
                        self.application(NSApp, open: [address])
                        if w.tabs.count != count + 1 || w.selected === webView || w.profile.id != "p123" {
                            failures.append("opening an Ark address lost the window's profile or opened in the wrong tab")
                        }
                        print(failures.isEmpty ? "SELFTEST PASS" : "SELFTEST FAIL: " + failures.joined(separator: "; "))
                        exit(failures.isEmpty ? 0 : 1)
                    }
                }
            }
        }
    }
    var lastOpened = ""

    func testTabs(_ w: ArkWindow, _ original: ArkWebView) -> [String] {
        var failures: [String] = []
        // Same width, from a handful of tabs through icon-only overflow.
        for (count, first, last, overflow) in [(3, 238, 238, false), (5, 171, 170, false),
                                               (22, 39, 38, false), (26, 38, 32, false), (35, 38, 32, true)] {
            var sizes = TabWidths(space: 852, count: count, hasActive: true)
            let widths = (0..<count).map { sizes.next(active: $0 == 0) }
            if widths.first != CGFloat(first) || widths.last != CGFloat(last) || sizes.overflow != overflow ||
                (widths.reduce(0, +) > 852) != overflow {
                failures.append("incorrect layout with \(count) tabs")
            }
        }
        if w.title != "Original" { failures.append("tab title didn't track the page") }
        let group = TabGroup("Research", color: .systemTeal)
        let second = addTab(in: w, from: original, group: group, foreground: false)
        if w.selected !== original || !second.isHidden { failures.append("background tab stole selection") }
        w.insert(original, at: w.end(of: group), group: group)
        if w.tabs != [second, original] { failures.append("reordering or joining a group failed") }
        w.profile = .init(id: "p123", name: "Alba")
        if let otherProfile = windows.first(where: { $0 !== w }) {
            otherProfile.merge(w)
            otherProfile.insert(second, at: 0, group: nil)
            if w.tabs != [second, original] || second.group !== group { failures.append("tabs moved between different profiles") }
        }
        w.duplicate(second)
        if w.tabs.count != 3 || w.tabs[1] !== w.selected || w.selected?.group !== group || w.profile.id != "p123" {
            failures.append("duplicating a tab lost its position, profile or group")
        }
        w.remove(w.tabs[1])
        group.color = .systemPink
        w.duplicate(original, wholeGroup: true)
        if w.tabs.count != 4 || w.groups.count != 2 || w.groups.last?.color != group.color ||
            w.profile.id != "p123" || w.selected !== w.tabs[3] {
            failures.append("duplicating a group lost its color, order or selection")
        }
        for copy in w.tabs.dropFirst(2) { w.remove(copy) }
        group.collapsed = true
        w.strip.refresh()
        let gap = w.strip.destination(at: 25)
        if gap.group !== group || gap.index != 2 { failures.append("collapsed group lost its drop target") }
        w.cycle(1)
        if group.collapsed || w.selected !== second || !original.isHidden { failures.append("cycling into a collapsed group failed") }
        let third = addTab(in: w, from: second)
        w.moveToWindow(second, wholeGroup: true)
        guard let other = windows.last, other !== w, other.tabs == [second, original], w.tabs == [third] else {
            return failures + ["group didn't move together"]
        }
        if other.profile.id != w.profile.id { failures.append("detaching a group lost the window profile") }
        w.merge(other)
        if windows.contains(other) || w.selected !== third || w.groups.count != 1 || w.groups.first !== group { failures.append("merging windows lost group or selection") }
        w.ungroup(group)
        w.moveToWindow(original)
        guard let detached = windows.last, detached !== w, detached.selected === original else {
            return failures + ["detaching failed"]
        }
        w.insert(original, at: 0, group: nil)
        w.remove(second)
        w.remove(third)
        if windows.contains(detached) || w.tabs != [original] || original.isHidden || !w.groups.isEmpty {
            failures.append("moving the last tab or closing background tabs failed")
        }
        let privatePage = addTab(in: w, from: original, url: URL(string: "http://127.0.0.1:9/?incognito=1#/"))
        let indicator = w.strip.subviews.compactMap { $0 as? NSButton }.first { $0.toolTip == "Home · Incognito" }
        if indicator?.isHidden != false { failures.append("the incognito icon was hidden on a private tab") }
        let linked = addTab(in: w, from: privatePage, url: URL(string: "http://127.0.0.1:9/#/saved"))
        let regular = addTab(in: w, from: privatePage)
        if indicator?.isHidden != true { failures.append("the incognito icon was visible on a regular tab") }
        if privatePage.configuration.websiteDataStore.isPersistent || linked.configuration.websiteDataStore.isPersistent
            || !regular.configuration.websiteDataStore.isPersistent {
            failures.append("incognito mode didn't follow the opened links")
        }
        for page in [privatePage, linked, regular] { w.remove(page) }
        return failures
    }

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
                for window in windows {
                    for page in window.tabs {
                        installPageScript(for: page, in: window)
                        let target = pendingAddresses.isEmpty ? url : Self.addressURL(pendingAddresses.removeFirst(), server: url) ?? url
                        page.load(URLRequest(url: target))
                    }
                }
                for address in pendingAddresses { openAddress(address, from: current) }
                pendingAddresses.removeAll()
            }
        }
    }

    func showError(_ msg: String) {
        current?.loadHTMLString(Self.page("Something went wrong", msg), baseURL: nil)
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

    // PDF links and popups can bypass the page's click handler. Ask the
    // running library at the point of departure, including in older tabs.
    func openExternal(_ url: URL) {
        guard let serverURL else { return }
        var request = URLRequest(url: serverURL.appendingPathComponent("api/offline"))
        request.cachePolicy = .reloadIgnoringLocalCacheData
        URLSession.shared.dataTask(with: request) { data, _, _ in
            guard let data, let mode = try? JSONDecoder().decode([String: Bool].self, from: data),
                  mode["offline"] == false else { return }
            DispatchQueue.main.async { NSWorkspace.shared.open(url) }
        }.resume()
    }

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        if let url = action.request.url, url.scheme?.lowercased() == "ark" {
            if action.navigationType == .linkActivated { openAddress(url, from: webView as? ArkWebView) }
            decisionHandler(.cancel)
            return
        }
        if let url = action.request.url, !isLocal(url) {
            if action.navigationType == .linkActivated || action.targetFrame == nil {
                openExternal(url)
            }
            decisionHandler(.cancel)
            return
        }
        decisionHandler(action.shouldPerformDownload ? .download : .allow)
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
        if url.scheme?.lowercased() == "ark" {
            if action.navigationType == .linkActivated { openAddress(url, from: webView as? ArkWebView) }
        } else if isLocal(url) && url.scheme?.hasPrefix("http") == true {
            let target = shellURL(url)
            lastOpened = target.absoluteString
            openWindow(target, from: webView as? ArkWebView)
        } else if !isLocal(url) {
            openExternal(url)
        }
        return nil
    }

    // File inputs include attachments and whole folders in Documents.
    func webView(_ webView: WKWebView, runOpenPanelWith parameters: WKOpenPanelParameters, initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping ([URL]?) -> Void) {
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = parameters.allowsMultipleSelection
        panel.canChooseDirectories = parameters.allowsDirectories
        panel.canChooseFiles = !parameters.allowsDirectories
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
        openWindow(target, from: current)
    }

    @objc func newIncognitoWindow(_ sender: Any?) {
        guard let serverURL, let url = URL(string: "?incognito=1#/", relativeTo: serverURL) else { return }
        openWindow(url.absoluteURL, from: current)
    }

    @objc func newTab(_ sender: Any?) {
        if let active { addTab(in: active, from: active.selected) }
    }
    @objc func closeTab(_ sender: Any?) {
        if let active, let tab = active.selected { active.remove(tab) }
    }
    @objc func nextTab(_ sender: Any?) { active?.cycle(1) }
    @objc func previousTab(_ sender: Any?) { active?.cycle(-1) }
    @objc func selectTab(_ sender: NSMenuItem) {
        guard let active else { return }
        let index = sender.tag == 9 ? active.tabs.count - 1 : sender.tag - 1
        if active.tabs.indices.contains(index) { active.select(active.tabs[index]) }
    }
    @objc func newGroup(_ sender: Any?) {
        if let active, let tab = active.selected { active.nameGroup(for: tab) }
    }
    @objc func detachTab(_ sender: Any?) {
        if let active, let tab = active.selected { active.moveToWindow(tab) }
    }
    @objc func combineWindows(_ sender: Any?) {
        guard let active else { return }
        for w in windows where w !== active && w.attachedSheet == nil { active.merge(w) }
    }

    // Find on page is drawn by the page itself, so it works inside articles too.
    @objc func findOpen(_ sender: Any?) { current?.evaluateJavaScript("window.arkFind && arkFind.open()") }
    @objc func findNext(_ sender: Any?) { current?.evaluateJavaScript("window.arkFind && arkFind.next()") }
    @objc func findPrevious(_ sender: Any?) { current?.evaluateJavaScript("window.arkFind && arkFind.previous()") }
    // Some menu shortcuts reach AppKit before the page sees keydown.
    // Give the active file editor first use of them in its own window.
    func editorCommand(_ key: String, fallback: @escaping () -> Void) {
        guard let view = current, view.url?.fragment?.hasPrefix("/documents?file=") == true else {
            fallback()
            return
        }
        view.evaluateJavaScript("window.arkEditorCommand?.('\(key)')") { handled, _ in
            if self.current === view && handled as? Bool != true { fallback() }
        }
    }
    @objc func undoEdit(_ sender: Any?) {
        editorCommand("z") { NSApp.sendAction(Selector(("undo:")), to: nil, from: sender) }
    }
    @objc func redoEdit(_ sender: Any?) {
        editorCommand("shift+z") { NSApp.sendAction(Selector(("redo:")), to: nil, from: sender) }
    }
    @objc func selectAllEdit(_ sender: Any?) {
        editorCommand("a") { NSApp.sendAction(#selector(NSText.selectAll(_:)), to: nil, from: sender) }
    }
    @objc func reload(_ sender: Any?) {
        if NSApp.currentEvent?.type == .keyDown { editorCommand("r") { self.current?.reload() } }
        else { current?.reload() }
    }
    @objc func goBack(_ sender: Any?) { current?.goBack() }
    @objc func goForward(_ sender: Any?) { current?.goForward() }
    @objc func focusAddress(_ sender: Any?) { current?.evaluateJavaScript("toolbar.focusAddress()") }
    @objc func goHome(_ sender: Any?) { current?.evaluateJavaScript("location.hash = '#/'") }
    @objc func openInBrowser(_ sender: Any?) {
        if NSApp.currentEvent?.type == .keyDown { editorCommand("b") { self.openPageInBrowser() } }
        else { openPageInBrowser() }
    }
    func openPageInBrowser() {
        if let u = current?.url, isLocal(u), u.scheme?.hasPrefix("http") == true { NSWorkspace.shared.open(u) }
        else if let u = serverURL { NSWorkspace.shared.open(u) }
    }
    // A focused PDF or sandboxed frame can consume input before the reader
    // sees it. Give the reader first chance at its shortcuts and Control-scroll.
    private func readerEvent(_ event: NSEvent) -> NSEvent? {
        guard !forwardingReaderEvent, let window = event.window as? ArkWindow, let view = window.selected,
              view.url?.fragment?.hasPrefix("/read?") == true else { return event }
        let modifiers = event.modifierFlags
        let script: String
        if event.type == .scrollWheel {
            guard modifiers.contains(.control), event.scrollingDeltaY != 0 else { return event }
            let point = view.convert(event.locationInWindow, from: nil)
            guard view.bounds.contains(point) else { return event }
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
        view.evaluateJavaScript(script) { [weak self, weak window, weak view] result, _ in
            guard let self, let view, window?.selected === view, (result as? Bool) != true else { return }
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
            (view.window as? ArkWindow)?.strip.updateZoom()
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
            item("New Incognito Window", #selector(newIncognitoWindow(_:)), "N", [.command, .shift]),
            item("New Tab", #selector(newTab(_:)), "t"),
            item("New Tab Group…", #selector(newGroup(_:)), ""),
            .separator(),
            item("Close Tab", #selector(closeTab(_:)), "w"),
            item("Close Window", #selector(NSWindow.performClose(_:)), "W", [.command, .shift]),
        ])
        add("Edit", [
            item("Undo", #selector(undoEdit(_:)), "z"),
            item("Redo", #selector(redoEdit(_:)), "Z"),
            .separator(),
            item("Cut", #selector(NSText.cut(_:)), "x"),
            item("Copy", #selector(NSText.copy(_:)), "c"),
            item("Paste", #selector(NSText.paste(_:)), "v"),
            item("Select All", #selector(selectAllEdit(_:)), "a"),
            .separator(),
            item("Find…", #selector(findOpen(_:)), "f"),
            item("Find Next", #selector(findNext(_:)), "g"),
            item("Find Previous", #selector(findPrevious(_:)), "G"),
        ])
        add("View", [
            item("Home", #selector(goHome(_:)), "H", [.command, .shift]),
            item("Open Location…", #selector(focusAddress(_:)), "l"),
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
        let shortcuts = NSMenuItem(title: "Go to Tab", action: nil, keyEquivalent: "")
        shortcuts.submenu = NSMenu(title: shortcuts.title)
        for n in 1...9 {
            let i = item(n == 9 ? "Last Tab" : "Tab \(n)", #selector(selectTab(_:)), String(n))
            i.tag = n
            shortcuts.submenu?.addItem(i)
        }
        add("Window", [
            item("Minimize", #selector(NSWindow.performMiniaturize(_:)), "m"),
            item("Zoom", #selector(NSWindow.performZoom(_:)), ""),
            .separator(),
            item("Move Tab to New Window", #selector(detachTab(_:)), ""),
            item("Merge Windows in This Profile", #selector(combineWindows(_:)), ""),
            .separator(),
            item("Next Tab", #selector(nextTab(_:)), "\t", .control),
            item("Previous Tab", #selector(previousTab(_:)), "\u{19}", [.control, .shift]),
            shortcuts,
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
