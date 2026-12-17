// Each tab owns a live page. Moving it between windows never reloads the URL.
import AppKit

final class TabGroup {
    var name: String
    var collapsed = false
    static let palette: [(String, NSColor)] = [
        ("Teal", .systemTeal), ("Indigo", .systemIndigo), ("Orange", .systemOrange), ("Pink", .systemPink),
        ("Green", .systemGreen), ("Blue", .systemBlue), ("Purple", .systemPurple), ("Red", .systemRed),
        ("Yellow", .systemYellow), ("Gray", .systemGray)
    ]
    var color: NSColor
    init(_ name: String, color: NSColor) {
        self.name = name
        self.color = color
    }
}

final class ArkWindow: NSWindow {
    private(set) var tabs: [ArkWebView] = []
    private(set) var selected: ArkWebView?
    let strip = TabStrip()
    unowned let owner: AppDelegate

    init(owner: AppDelegate) {
        self.owner = owner
        super.init(contentRect: NSRect(x: 0, y: 0, width: 1240, height: 840),
                   styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
                   backing: .buffered, defer: false)
        tabbingMode = .disallowed
        titleVisibility = .hidden
        titlebarAppearsTransparent = true
        toolbar = NSToolbar(identifier: "ark")
        toolbar?.showsBaselineSeparator = false
        toolbarStyle = .unifiedCompact
        minSize = NSSize(width: 640, height: 480)
        delegate = owner
        isReleasedWhenClosed = false
        let view = contentView!
        strip.frame = NSRect(x: 0, y: view.bounds.height - TabStrip.height, width: view.bounds.width, height: TabStrip.height)
        strip.autoresizingMask = [.width, .minYMargin]
        view.addSubview(strip)
    }

    // A group's members are always contiguous. No separate list to keep in sync
    // when the last member leaves a group or a window.
    var groups: [TabGroup] {
        var result: [TabGroup] = []
        for tab in tabs {
            if let group = tab.group, group !== result.last { result.append(group) }
        }
        return result
    }

    func end(of group: TabGroup?) -> Int {
        guard let group, let i = tabs.lastIndex(where: { $0.group === group }) else { return tabs.count }
        return i + 1
    }

    func select(_ tab: ArkWebView) {
        guard tabs.contains(tab) else { return }
        if selected !== tab { selected?.isHidden = true }
        selected = tab
        tab.group?.collapsed = false
        tab.isHidden = false
        strip.appearance = tab.pageAppearance
        title = tab.caption
        makeFirstResponder(tab)
        strip.refresh(reveal: tab)
    }

    func cycle(_ delta: Int) {
        guard let selected, let i = tabs.firstIndex(of: selected) else { return }
        select(tabs[(i + delta + tabs.count) % tabs.count])
    }

    func remove(_ tab: ArkWebView) {
        guard let i = tabs.firstIndex(of: tab) else { return }
        remove(i..<(i + 1))
    }

    private func remove(_ range: Range<Int>) {
        for page in tabs[range] { page.removeFromSuperview() }
        tabs.removeSubrange(range)
        if tabs.isEmpty {
            selected = nil
            close()
        } else if let selected, tabs.contains(selected) {
            strip.refresh()
        } else {
            select(tabs[min(range.lowerBound, tabs.count - 1)])
        }
    }

    func insert(_ tab: ArkWebView, at index: Int, group: TabGroup?, foreground: Bool = true) {
        tab.group = group
        insert([tab], at: index, activating: foreground ? tab : nil)
    }

    // A tab, a whole group or a whole window moves as one contiguous block.
    // Index is a gap in the original row, before the block is removed.
    private func insert(_ pages: [ArkWebView], at index: Int, activating page: ArkWebView?) {
        guard let first = pages.first else { return }
        var gap = index
        if let source = first.window as? ArkWindow, let start = source.tabs.firstIndex(of: first) {
            let range = start..<(start + pages.count)
            if source === self {
                tabs.removeSubrange(range)
                gap -= min(pages.count, max(0, gap - start))
            } else {
                source.remove(range)
            }
        }
        for tab in pages where tab.window !== self {
            tab.frame = NSRect(x: 0, y: 0, width: strip.frame.width, height: strip.frame.minY)
            tab.autoresizingMask = [.width, .height]
            tab.isHidden = true
            contentView!.addSubview(tab)
        }
        tabs.insert(contentsOf: pages, at: gap)
        if let page { select(page) }
        else if selected == nil { select(first) }
        else { strip.refresh(reveal: selected) }
    }

    func moveGroup(_ group: TabGroup, to destination: ArkWindow, at index: Int) {
        let pages = tabs.filter { $0.group === group }
        let active = pages.first { $0 === selected } ?? pages.first
        destination.insert(pages, at: index, activating: active)
    }

    func moveToWindow(_ tab: ArkWebView, wholeGroup: Bool = false, at point: NSPoint? = nil) {
        let moveWindow = tabs.count == 1 || (wholeGroup && tabs.allSatisfy { $0.group === tab.group })
        let destination = moveWindow ? self : owner.makeWindow()
        if destination !== self {
            if wholeGroup, let group = tab.group { moveGroup(group, to: destination, at: 0) }
            else { destination.insert(tab, at: 0, group: nil) }
        }
        if let point {
            destination.setFrameTopLeftPoint(NSPoint(x: point.x - 130, y: point.y + 20))
            destination.setFrame(destination.constrainFrameRect(destination.frame, to: destination.screen), display: false)
        }
        if !selfTest { destination.makeKeyAndOrderFront(nil) }
    }

    func merge(_ other: ArkWindow) {
        guard other !== self else { return }
        insert(other.tabs, at: tabs.count, activating: nil)
    }

    func duplicate(_ tab: ArkWebView, wholeGroup: Bool = false) {
        guard let index = tabs.firstIndex(of: tab) else { return }
        if wholeGroup, let group = tab.group {
            let copy = TabGroup(group.name + " copy", color: group.color)
            let start = end(of: group)
            let members = tabs.filter { $0.group === group }
            let active = members.first { $0 === selected } ?? tab
            for (offset, page) in members.enumerated() {
                owner.addTab(in: self, from: page, url: page.url ?? owner.serverURL, group: copy,
                             foreground: page === active, at: start + offset)
            }
        } else {
            owner.addTab(in: self, from: tab, url: tab.url ?? owner.serverURL, group: tab.group, at: index + 1)
        }
    }

    func ungroup(_ group: TabGroup) {
        for tab in tabs where tab.group === group { tab.group = nil }
        strip.refresh(reveal: selected)
    }

    func nameGroup(for tab: ArkWebView, editing group: TabGroup? = nil) {
        let alert = NSAlert()
        alert.messageText = group == nil ? "New Tab Group" : "Edit Tab Group"
        let field = NSTextField(frame: NSRect(x: 0, y: 36, width: 260, height: 24))
        field.placeholderString = "Group name"
        field.stringValue = group?.name ?? ""
        let accessory = NSView(frame: NSRect(x: 0, y: 0, width: 260, height: 60))
        let picker = NSPopUpButton(frame: NSRect(x: -3, y: 0, width: 266, height: 28))
        picker.setAccessibilityLabel("Group color")
        for (name, color) in TabGroup.palette {
            picker.addItem(withTitle: name)
            picker.lastItem?.image = NSImage(size: NSSize(width: 14, height: 14), flipped: false) { rect in
                color.setFill()
                NSBezierPath(ovalIn: rect.insetBy(dx: 1, dy: 1)).fill()
                return true
            }
        }
        let used = groups.map(\.color)
        picker.selectItem(at: TabGroup.palette.firstIndex { _, color in
            group.map { $0.color == color } ?? !used.contains(color)
        } ?? 0)
        accessory.addSubview(field)
        accessory.addSubview(picker)
        alert.accessoryView = accessory
        alert.addButton(withTitle: group == nil ? "Create" : "Save")
        alert.addButton(withTitle: "Cancel")
        alert.window.initialFirstResponder = field
        alert.beginSheetModal(for: self) { response in
            let name = field.stringValue.trimmingCharacters(in: .whitespacesAndNewlines)
            guard response == .alertFirstButtonReturn, !name.isEmpty, tab.window === self else { return }
            let color = TabGroup.palette[picker.indexOfSelectedItem].1
            if let group {
                group.color = color
                group.name = name
                self.strip.refresh()
            } else {
                let gap = tab.group == nil ? self.tabs.firstIndex(of: tab)! : self.end(of: tab.group)
                self.insert(tab, at: gap, group: TabGroup(name, color: color))
            }
        }
    }
}

// Menus are built on demand, so their actions refer to pages, never stale indexes.
private final class TabCommand: NSMenuItem {
    let run: () -> Void
    init(_ title: String, _ run: @escaping () -> Void) {
        self.run = run
        super.init(title: title, action: #selector(invoke), keyEquivalent: "")
        target = self
    }
    required init(coder: NSCoder) { fatalError() }
    @objc private func invoke() { run() }
}

private enum TabColors {
    static var dark: Bool { NSAppearance.currentDrawing().bestMatch(from: [.darkAqua, .aqua]) == .darkAqua }
    static var background: NSColor {
        dark ? NSColor(white: 0.17, alpha: 1) : NSColor(srgbRed: 0.87, green: 0.89, blue: 0.93, alpha: 1)
    }
    // Match --tab-panel so the selected tab flows into the web toolbar.
    static var panel: NSColor { dark ? NSColor(white: 60 / 255, alpha: 1) : .white }
    static var text: NSColor { NSColor(white: dark ? 0.9 : 0.12, alpha: 1) }
    static var hover: NSColor { text.withAlphaComponent(0.09) }
}

// Paint the tabs on a common surface. The concave corners extend into the
// adjacent tabs without overlapping their hit areas or clipping their icons.
private final class TabRow: NSView {
    var buttons: [TabButton] = []
    override func draw(_ dirtyRect: NSRect) {
        TabColors.background.setFill()
        dirtyRect.fill()
        for (i, button) in buttons.enumerated() where button.frame.insetBy(dx: -12, dy: 0).intersects(dirtyRect) {
            let f = button.frame
            let x = f.minX + 3, y = f.maxY - 6, right = f.maxX - 3
            if button.active {
                let path = NSBezierPath()
                path.move(to: NSPoint(x: x - 12, y: 0))
                path.curve(to: NSPoint(x: x, y: 12), controlPoint1: NSPoint(x: x - 5.4, y: 0), controlPoint2: NSPoint(x: x, y: 5.4))
                path.line(to: NSPoint(x: x, y: y - 10))
                path.curve(to: NSPoint(x: x + 10, y: y), controlPoint1: NSPoint(x: x, y: y - 4.5), controlPoint2: NSPoint(x: x + 4.5, y: y))
                path.line(to: NSPoint(x: right - 10, y: y))
                path.curve(to: NSPoint(x: right, y: y - 10), controlPoint1: NSPoint(x: right - 4.5, y: y), controlPoint2: NSPoint(x: right, y: y - 4.5))
                path.line(to: NSPoint(x: right, y: 12))
                path.curve(to: NSPoint(x: right + 12, y: 0), controlPoint1: NSPoint(x: right, y: 5.4), controlPoint2: NSPoint(x: right + 5.4, y: 0))
                path.close()
                TabColors.panel.setFill()
                path.fill()
            } else if button.hovered && !button.header {
                TabColors.hover.setFill()
                NSBezierPath(roundedRect: f.insetBy(dx: 3, dy: 6), xRadius: 10, yRadius: 10).fill()
            }
            let next = i + 1 < buttons.count ? buttons[i + 1] : nil
            if !button.active && !button.hovered && !button.header && next?.active != true && next?.hovered != true && next?.header != true {
                TabColors.text.withAlphaComponent(0.105).setFill()
                NSBezierPath(roundedRect: NSRect(x: f.maxX - 1, y: 12, width: 2, height: 16), xRadius: 1, yRadius: 1).fill()
            }
        }
        for button in buttons {
            let f = button.frame
            if let group = button.group, !group.collapsed {
                group.color.setFill()
                NSRect(x: f.minX, y: 0, width: f.width, height: 2).fill()
            }
        }
    }
}

private class HoverButton: NSButton {
    var filled = false
    var hovered = false {
        didSet {
            needsDisplay = true
            superview?.setNeedsDisplay(frame.insetBy(dx: -3, dy: 0))
        }
    }
    private var area: NSTrackingArea?
    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        if let area { removeTrackingArea(area) }
        let tracking = NSTrackingArea(rect: .zero, options: [.mouseEnteredAndExited, .activeInKeyWindow, .inVisibleRect], owner: self)
        addTrackingArea(tracking)
        area = tracking
    }
    override func mouseEntered(with event: NSEvent) { hovered = true }
    override func mouseExited(with event: NSEvent) { hovered = false }
    override func draw(_ dirtyRect: NSRect) {
        if hovered || isHighlighted || filled {
            TabColors.hover.setFill()
            NSBezierPath(roundedRect: bounds, xRadius: 10, yRadius: 10).fill()
        }
        super.draw(dirtyRect)
    }
}

private final class TabButton: HoverButton {
    let tab: ArkWebView
    let header: Bool
    var group: TabGroup? { tab.group }
    var host: ArkWindow { window as! ArkWindow }
    private let labelFont = NSFont.systemFont(ofSize: 12)
    private lazy var close = iconButton("xmark", "Close Tab", self, #selector(closeTab))
    var active: Bool {
        let selected = (tab.window as? ArkWindow)?.selected
        return header ? group?.collapsed == true && group === selected?.group : tab === selected
    }
    var headerWidth: CGFloat { min(144, ceil((title as NSString).size(withAttributes: [.font: labelFont]).width) + 28) }

    init(_ tab: ArkWebView, header: Bool) {
        self.tab = tab
        self.header = header
        super.init(frame: .zero)
        isBordered = false
        target = self
        action = #selector(activate)
        if header, let group {
            let count = (tab.window as! ArkWindow).tabs.filter { $0.group === group }.count
            title = group.name + (group.collapsed ? " (\(count))" : "")
            toolTip = "\(group.name) · \(count) tabs"
        } else {
            title = tab.caption
            toolTip = title
            close.symbolConfiguration = .init(pointSize: 9, weight: .bold)
            addSubview(close)
        }
        setAccessibilityLabel(toolTip)
        setAccessibilitySelected(active)
    }
    required init?(coder: NSCoder) { fatalError() }

    override func layout() {
        super.layout()
        guard !header else { return }
        close.isHidden = !active && bounds.width < 96
        close.frame = NSRect(x: bounds.width < 48 ? floor(bounds.midX) - 10 : bounds.width - 29,
                             y: 10, width: 20, height: 20)
    }

    override func draw(_ dirtyRect: NSRect) {
        let width = bounds.width
        let text = title as NSString
        var left: CGFloat = active ? 11 : 12
        var right = width - (header || close.isHidden ? 12 : 35)
        var ink = TabColors.text
        if header, let group {
            let chip = bounds.insetBy(dx: 6, dy: 10)
            group.color.setFill()
            NSBezierPath(roundedRect: chip, xRadius: 6, yRadius: 6).fill()
            let rgb = group.color.usingColorSpace(.sRGB) ?? .black
            let luminance = 0.21 * rgb.redComponent + 0.72 * rgb.greenComponent + 0.07 * rgb.blueComponent
            ink = luminance > 0.54 ? .black : .white
            left = 14
            right = width - 14
        } else {
            if !active { ink = ink.withAlphaComponent(0.84) }
            if active && width < 48 { return }
            if !active || width >= 66 {
                let compact = width < 48
                let icon = tab.favicon ?? NSApp.applicationIconImage
                icon?.draw(in: NSRect(x: compact ? floor((width - 16) / 2) : left, y: 12, width: 16, height: 16),
                           from: .zero, operation: .sourceOver, fraction: 1, respectFlipped: true, hints: nil)
                if compact { return }
                left += 24
            }
        }
        guard right > left else { return }
        let attrs: [NSAttributedString.Key: Any] = [.font: labelFont, .foregroundColor: ink]
        let size = text.size(withAttributes: attrs)
        let clip = NSRect(x: left, y: 8, width: right - left, height: 24)
        NSGraphicsContext.saveGraphicsState()
        clip.clip()
        text.draw(at: NSPoint(x: left, y: ceil((40 - size.height) / 2)), withAttributes: attrs)
        if size.width > clip.width {
            let base = header ? group!.color : active ? TabColors.panel : TabColors.background
            let color = hovered && !active && !header ? base.blended(withFraction: 0.09, of: TabColors.text) ?? base : base
            let fade = min(12, clip.width)
            NSGradient(starting: color.withAlphaComponent(0), ending: color)?.draw(in: NSRect(x: right - fade, y: 8, width: fade, height: 24), angle: 0)
        }
        NSGraphicsContext.restoreGraphicsState()
    }

    @objc private func closeTab() { host.remove(tab) }
    @objc fileprivate func activate() {
        if header, let group {
            group.collapsed.toggle()
            host.strip.refresh()
        } else { host.select(tab) }
    }

    override func menu(for event: NSEvent) -> NSMenu? {
        let menu = NSMenu()
        let w = host, page = tab
        if header, let group {
            menu.addItem(TabCommand("New Tab in Group") { w.owner.addTab(in: w, from: page, group: group) })
            menu.addItem(TabCommand("Edit Group Name and Color…") { w.nameGroup(for: page, editing: group) })
            menu.addItem(TabCommand("Duplicate Group") { w.duplicate(page, wholeGroup: true) })
            if w.tabs.contains(where: { $0.group !== group }) {
                menu.addItem(TabCommand("Move Group to New Window") { w.moveToWindow(page, wholeGroup: true) })
            }
            menu.addItem(TabCommand("Ungroup") { w.ungroup(group) })
        } else {
            menu.addItem(TabCommand("Duplicate Tab") { w.duplicate(page) })
            if group != nil {
                menu.addItem(TabCommand("Duplicate Group") { w.duplicate(page, wholeGroup: true) })
            }
            menu.addItem(.separator())
            menu.addItem(TabCommand("New Tab Group…") { w.nameGroup(for: page) })
            for g in w.groups where g !== group {
                menu.addItem(TabCommand("Move to “\(g.name)”") { w.insert(page, at: w.end(of: g), group: g) })
            }
            if let group {
                menu.addItem(TabCommand("Remove from Group") { w.insert(page, at: w.end(of: group), group: nil) })
            }
            menu.addItem(.separator())
            if w.tabs.count > 1 {
                menu.addItem(TabCommand("Move Tab to New Window") { w.moveToWindow(page) })
            }
            menu.addItem(TabCommand("Close Tab") { w.remove(page) })
        }
        return menu
    }

    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
    override var mouseDownCanMoveWindow: Bool { false }
    override func mouseDown(with event: NSEvent) {
        host.strip.track(self, down: event)
    }
}

private func iconButton(_ symbol: String, _ label: String, _ target: AnyObject, _ action: Selector, filled: Bool = false) -> NSButton {
    let button = HoverButton(image: NSImage(systemSymbolName: symbol, accessibilityDescription: label)!, target: target, action: action)
    button.filled = filled
    button.isBordered = false
    button.bezelStyle = .inline
    button.symbolConfiguration = .init(pointSize: 12, weight: .semibold)
    button.toolTip = label
    return button
}

// Keep the switcher independent of the visible row. It includes collapsed
// groups and lets the user reach an offscreen tab without scrolling the bar.
private final class TabSearch: NSViewController, NSSearchFieldDelegate, NSTableViewDataSource, NSTableViewDelegate {
    weak var host: ArkWindow?
    weak var popover: NSPopover?
    private let search = NSSearchField()
    private let table = NSTableView()
    private let empty = NSTextField(labelWithString: "No matching tabs")
    private var matches: [ArkWebView] = []

    override func loadView() {
        view = NSView(frame: NSRect(x: 0, y: 0, width: 340, height: 340))
        search.frame = NSRect(x: 12, y: 300, width: 316, height: 28)
        search.placeholderString = "Search tabs and groups"
        search.delegate = self
        view.addSubview(search)
        let scroll = NSScrollView(frame: NSRect(x: 0, y: 8, width: 340, height: 284))
        scroll.hasVerticalScroller = true
        scroll.drawsBackground = false
        table.headerView = nil
        table.rowHeight = 32
        table.backgroundColor = .clear
        table.addTableColumn(NSTableColumn(identifier: .init("title")))
        table.columnAutoresizingStyle = .lastColumnOnlyAutoresizingStyle
        table.delegate = self
        table.dataSource = self
        table.target = self
        table.action = #selector(openSelected)
        scroll.documentView = table
        table.sizeLastColumnToFit()
        view.addSubview(scroll)
        empty.frame = NSRect(x: 16, y: 258, width: 300, height: 22)
        empty.textColor = .secondaryLabelColor
        view.addSubview(empty)
    }

    override func viewDidAppear() {
        super.viewDidAppear()
        search.stringValue = ""
        filter()
        view.window?.makeFirstResponder(search)
    }

    func controlTextDidChange(_ obj: Notification) { filter() }
    private func filter() {
        let query = search.stringValue.trimmingCharacters(in: .whitespacesAndNewlines)
        matches = host?.tabs.filter { tab in
            query.isEmpty || tab.caption.localizedCaseInsensitiveContains(query) ||
                tab.group?.name.localizedCaseInsensitiveContains(query) == true
        } ?? []
        table.reloadData()
        empty.isHidden = !matches.isEmpty
        if matches.isEmpty { return }
        let row = matches.firstIndex { $0 === host?.selected } ?? 0
        table.selectRowIndexes(IndexSet(integer: row), byExtendingSelection: false)
        table.scrollRowToVisible(row)
    }
    func numberOfRows(in tableView: NSTableView) -> Int { matches.count }
    func tableView(_ tableView: NSTableView, viewFor tableColumn: NSTableColumn?, row: Int) -> NSView? {
        let tab = matches[row]
        let cell = NSTableCellView()
        let icon = NSImageView(frame: NSRect(x: 4, y: 8, width: 16, height: 16))
        icon.image = tab.favicon ?? NSApp.applicationIconImage
        cell.addSubview(icon)
        let label = NSTextField(labelWithString: (tab.group.map { "\($0.name)  /  " } ?? "") + tab.caption)
        label.lineBreakMode = .byTruncatingTail
        label.frame = NSRect(x: 30, y: 6, width: 266, height: 19)
        cell.textField = label
        cell.toolTip = label.stringValue
        cell.addSubview(label)
        return cell
    }
    func control(_ control: NSControl, textView: NSTextView, doCommandBy command: Selector) -> Bool {
        switch command {
        case #selector(NSResponder.insertNewline(_:)): openSelected()
        case #selector(NSResponder.cancelOperation(_:)): popover?.performClose(nil)
        case #selector(NSResponder.moveUp(_:)), #selector(NSResponder.moveDown(_:)):
            guard !matches.isEmpty else { return true }
            let step = command == #selector(NSResponder.moveUp(_:)) ? -1 : 1
            let row = (table.selectedRow + step + matches.count) % matches.count
            table.selectRowIndexes(IndexSet(integer: row), byExtendingSelection: false)
            table.scrollRowToVisible(row)
        default: return false
        }
        return true
    }
    @objc private func openSelected() {
        guard matches.indices.contains(table.selectedRow) else { return }
        let tab = matches[table.selectedRow]
        popover?.performClose(nil)
        host?.select(tab)
    }
    override func viewDidDisappear() {
        super.viewDidDisappear()
        matches = []
        table.reloadData()
    }
}

// Share whole points from left to right. At the narrowest sizes reserve
// enough space for the active tab's close button before dividing the rest.
struct TabWidths {
    let overflow: Bool
    private let base: CGFloat
    private var extra: CGFloat
    private let reserveActive: Bool

    init(space: CGFloat, count: Int, hasActive: Bool) {
        let n = CGFloat(count)
        overflow = space < n * 32 + (hasActive ? 6 : 0)
        reserveActive = hasActive && space < n * 38
        let shared = space - (reserveActive ? 38 : 0)
        let others = max(1, n - (reserveActive ? 1 : 0))
        base = min(238, max(32, floor(shared / others)))
        extra = base == 238 ? 0 : shared - base * others
    }

    mutating func next(active: Bool) -> CGFloat {
        if active && reserveActive { return 38 }
        if extra < 1 { return base }
        extra -= 1
        return base + 1
    }
}

private final class TabScrollView: NSScrollView {
    override func scrollWheel(with event: NSEvent) {
        guard let row = documentView, row.bounds.width > bounds.width,
              abs(event.scrollingDeltaY) > abs(event.scrollingDeltaX) else {
            super.scrollWheel(with: event)
            return
        }
        let delta = event.scrollingDeltaY * (event.hasPreciseScrollingDeltas ? 1 : 32)
        row.scroll(NSPoint(x: contentView.bounds.minX - delta, y: 0))
    }
}

final class TabStrip: NSView {
    static let height: CGFloat = 40
    private let scroll = TabScrollView()
    private let row = TabRow()
    private var buttons: [TabButton] { row.buttons }
    private lazy var back = iconButton("chevron.left", "Scroll Tabs Left", self, #selector(scrollTabs(_:)))
    private lazy var forward = iconButton("chevron.right", "Scroll Tabs Right", self, #selector(scrollTabs(_:)))
    private let marker = NSBox()
    private var host: ArkWindow { window as! ArkWindow }
    private lazy var plus = iconButton("plus", "New Tab (⌘T)", self, #selector(createTab))
    private lazy var home: NSButton = {
        let button = HoverButton(image: NSApp.applicationIconImage, target: self, action: #selector(goHome))
        button.isBordered = false
        button.imageScaling = .scaleProportionallyDown
        return button
    }()
    private lazy var profile: NSButton = {
        let button = HoverButton(title: "", target: self, action: #selector(switchProfile))
        button.isBordered = false
        button.filled = true
        button.font = .systemFont(ofSize: 13, weight: .semibold)
        return button
    }()
    private var popover: NSPopover?
    private lazy var list = iconButton("magnifyingglass", "Search Tabs (⇧⌘A)", self, #selector(showTabs), filled: true)

    override init(frame: NSRect) {
        super.init(frame: frame)
        scroll.drawsBackground = false
        scroll.automaticallyAdjustsContentInsets = false
        scroll.documentView = row
        scroll.horizontalScrollElasticity = .none
        addSubview(scroll)
        addSubview(back)
        addSubview(forward)
        addSubview(plus)
        addSubview(list)
        addSubview(home)
        addSubview(profile)
        marker.boxType = .custom
        marker.borderWidth = 0
        marker.fillColor = .controlAccentColor
        marker.isHidden = true
        row.addSubview(marker)
    }
    required init?(coder: NSCoder) { fatalError() }

    @objc private func scrollTabs(_ sender: NSButton) {
        let distance = scroll.bounds.width * (sender === back ? -0.75 : 0.75)
        row.scroll(NSPoint(x: scroll.contentView.bounds.minX + distance, y: 0))
    }
    @objc private func goHome() { host.selected?.evaluateJavaScript("document.querySelector('.brand')?.click()") }
    @objc private func switchProfile() { host.selected?.evaluateJavaScript("document.getElementById('profile')?.click()") }

    func updateControls() {
        let name = host.selected?.profileName ?? ""
        profile.isHidden = name.isEmpty
        profile.title = String(name.prefix(1)).uppercased()
        profile.toolTip = "Switch profile · " + name
        profile.setAccessibilityLabel(profile.toolTip)
        let incognito = host.selected?.configuration.websiteDataStore.isPersistent == false
        home.image = incognito ? NSImage(systemSymbolName: "shield", accessibilityDescription: "Incognito") : NSApp.applicationIconImage
        home.toolTip = incognito ? "Home · Incognito" : "Ark Home"
        home.setAccessibilityLabel(home.toolTip)
    }

    @objc private func createTab() { host.owner.addTab(in: host, from: host.selected) }
    @objc func showTabs() {
        if let popover, popover.isShown { popover.performClose(nil); return }
        let picker = TabSearch()
        let panel = NSPopover()
        panel.behavior = .transient
        panel.contentViewController = picker
        panel.appearance = appearance
        picker.host = host
        picker.popover = panel
        popover = panel
        panel.show(relativeTo: list.bounds, of: list, preferredEdge: .minY)
    }

    func updateTitle(_ page: ArkWebView) {
        guard let button = buttons.first(where: { !$0.header && $0.tab === page }) else { return }
        button.needsDisplay = true
        button.title = page.caption
        button.toolTip = page.caption
        button.setAccessibilityLabel(page.caption)
    }

    func refresh(reveal: ArkWebView? = nil) {
        updateControls()
        buttons.forEach { $0.removeFromSuperview() }
        row.buttons.removeAll()
        var previous: TabGroup?
        for tab in host.tabs {
            if let group = tab.group, group !== previous { row.buttons.append(TabButton(tab, header: true)) }
            previous = tab.group
            if tab.group?.collapsed != true { row.buttons.append(TabButton(tab, header: false)) }
        }
        for button in buttons { row.addSubview(button, positioned: .below, relativeTo: marker) }
        row.needsDisplay = true
        needsLayout = true
        layoutSubtreeIfNeeded()
        guard let reveal else { return }
        let visible = buttons.first { button in
            if reveal.group?.collapsed == true { return button.header && button.group === reveal.group }
            return !button.header && button.tab === reveal
        }
        if let visible { visible.scrollToVisible(visible.bounds) }
    }

    // Leave the space beside the tabs available for moving the window.
    override func hitTest(_ point: NSPoint) -> NSView? {
        let hit = super.hitTest(point)
        return hit === row || hit === scroll || hit === scroll.contentView ? self : hit
    }
    override func mouseDown(with event: NSEvent) { window?.performDrag(with: event) }

    override func draw(_ dirtyRect: NSRect) {
        TabColors.background.setFill()
        dirtyRect.fill()
    }

    override func layout() {
        super.layout()
        let start: CGFloat = window?.styleMask.contains(.fullScreen) == true ? 8 : 92
        home.frame = NSRect(x: start, y: 5, width: 30, height: 30)
        profile.frame = NSRect(x: bounds.width - 38, y: 6, width: 28, height: 28)
        list.frame = NSRect(x: home.frame.maxX + 4, y: 6, width: 28, height: 28)
        // Each tab owns half of the 6pt gap on either side. Leave space at
        // the trailing edge for the plus button and a window drag target.
        let left = list.frame.maxX + 3
        let available = max(0, profile.frame.minX - left - 85)
        let fixed = buttons.filter(\.header).reduce(CGFloat(0)) { $0 + $1.headerWidth }
        var widths = TabWidths(space: available - fixed, count: buttons.filter { !$0.header }.count,
                               hasActive: buttons.contains { !$0.header && $0.active })
        let inset: CGFloat = widths.overflow ? 28 : 0
        back.isHidden = !widths.overflow
        forward.isHidden = !widths.overflow
        back.frame = NSRect(x: left, y: 6, width: 28, height: 28)
        forward.frame = NSRect(x: left + available - 28, y: 6, width: 28, height: 28)
        let viewport = max(0, available - inset * 2)
        scroll.frame = NSRect(x: left + inset - 10, y: 0, width: viewport + 20, height: bounds.height)
        var x: CGFloat = 10 // room for the bottom curves
        for button in buttons {
            let size = button.header ? button.headerWidth : widths.next(active: button.active)
            button.frame = NSRect(x: x, y: 0, width: size, height: bounds.height)
            x += size
        }
        row.setFrameSize(NSSize(width: max(x + 10, scroll.bounds.width), height: bounds.height))
        row.needsDisplay = true
        plus.frame = NSRect(x: left + min(x - 10, available) + 3, y: 6, width: 28, height: 28)
        if widths.overflow, let selected = buttons.first(where: \.active) {
            selected.scrollToVisible(selected.bounds.insetBy(dx: -10, dy: 0))
        }
    }

    // Dropping on a group label appends to it. Before the label and after
    // the last member are ungrouped gaps, even for a collapsed group.
    func destination(at x: CGFloat, wholeGroup: Bool = false) -> (index: Int, group: TabGroup?, line: CGFloat) {
        for button in buttons {
            let f = button.frame
            if wholeGroup, button.group != nil && !button.header { continue }
            if x < f.minX + (button.header && !wholeGroup ? 6 : f.width / 2) {
                return (host.tabs.firstIndex(of: button.tab)!, button.header ? nil : button.group, f.minX)
            }
            if button.header && !wholeGroup && x < f.maxX {
                let end = buttons.last(where: { $0.group === button.group })?.frame.maxX ?? f.maxX
                return (host.end(of: button.group), button.group, end)
            }
        }
        return (host.tabs.count, nil, buttons.last?.frame.maxX ?? 0)
    }

    private var dragPoint = NSPoint.zero
    private func indicate(_ screen: NSPoint, wholeGroup: Bool) -> (Int, TabGroup?) {
        dragPoint = screen
        let point = host.convertPoint(fromScreen: screen)
        let gap = destination(at: row.convert(point, from: nil).x, wholeGroup: wholeGroup)
        marker.frame = NSRect(x: min(row.bounds.width - 3, max(0, gap.line - 1)), y: 2, width: 3, height: 36)
        marker.fillColor = gap.group?.color ?? .controlAccentColor
        marker.isHidden = false
        return (gap.index, gap.group)
    }

    // Track only our own windows. A floating, click-through preview follows the
    // pointer outside the source window. Escape discards the whole gesture.
    fileprivate func track(_ button: TabButton, down: NSEvent) {
        let tab = button.tab, group = button.header ? tab.group : nil
        let source = host
        var preview: NSPanel?
        var target: ArkWindow?
        defer {
            preview?.orderOut(nil)
            target?.strip.marker.isHidden = true
        }
        let timer = Timer(timeInterval: 0.05, repeats: true) { _ in
            guard let strip = target?.strip, !strip.back.isHidden else { return }
            let edge = strip.scroll.convert(strip.host.convertPoint(fromScreen: strip.dragPoint), from: nil).x
            guard edge < 20 || edge > strip.scroll.bounds.width - 20 else { return }
            let x = strip.scroll.contentView.bounds.minX + (edge < 20 ? -16 : 16)
            strip.row.scroll(NSPoint(x: x, y: 0))
            _ = strip.indicate(strip.dragPoint, wholeGroup: group != nil)
        }
        RunLoop.main.add(timer, forMode: .eventTracking)
        defer { timer.invalidate() }
        while let e = source.nextEvent(matching: [.leftMouseDragged, .leftMouseUp, .keyDown]) {
            if e.type == .keyDown {
                if e.keyCode == 53 { return }
                continue
            }
            let p = e.locationInWindow
            if preview == nil {
                if e.type == .leftMouseUp { button.activate(); return }
                if hypot(p.x - down.locationInWindow.x, p.y - down.locationInWindow.y) < 5 { continue }
                let panel = NSPanel(contentRect: button.bounds, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
                panel.ignoresMouseEvents = true
                panel.level = .floating
                panel.hasShadow = true
                panel.alphaValue = 0.88
                if let rep = button.bitmapImageRepForCachingDisplay(in: button.bounds) {
                    button.cacheDisplay(in: button.bounds, to: rep)
                    let image = NSImage(size: button.bounds.size)
                    image.addRepresentation(rep)
                    panel.contentView = NSImageView(image: image)
                }
                preview = panel
            }
            let screen = source.convertPoint(toScreen: p)
            preview?.setFrameTopLeftPoint(NSPoint(x: screen.x + 10, y: screen.y - 10))
            preview?.orderFront(nil)
            let number = NSWindow.windowNumber(at: screen, belowWindowWithWindowNumber: 0)
            target?.strip.marker.isHidden = true
            target = source.owner.windows.first { w in
                w.windowNumber == number && w.attachedSheet == nil &&
                    w.strip.bounds.contains(w.strip.convert(w.convertPoint(fromScreen: screen), from: nil))
            }
            if let target {
                let (index, join) = target.strip.indicate(screen, wholeGroup: group != nil)
                if e.type == .leftMouseUp {
                    if let group { source.moveGroup(group, to: target, at: index) }
                    else { target.insert(tab, at: index, group: join) }
                    target.makeKeyAndOrderFront(nil)
                }
            } else if e.type == .leftMouseUp {
                source.moveToWindow(tab, wholeGroup: group != nil, at: screen)
            }
            if e.type == .leftMouseUp { return }
        }
    }
}
