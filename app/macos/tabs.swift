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
    struct Profile {
        var id: String
        var name: String?
        var color: NSColor?
        var darkInk = false
        var multiple = false
        var bindingLight: NSColor?
        var bindingDark: NSColor?
        var tile: NSColor?
        var hideOutline: Bool

        init(id: String = "default", name: String? = nil) {
            self.id = id
            self.name = name
            self.hideOutline = id == "default"
        }
    }

    private(set) var tabs: [ArkWebView] = []
    private(set) var selected: ArkWebView?
    var profile = Profile()
    var isSwitchingProfile = false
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
        strip.edge.frame = NSRect(x: 0, y: 0, width: BindingEdge.width + 19, height: strip.frame.minY)
        strip.edge.autoresizingMask = [.height]
        view.addSubview(strip.edge)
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
        if let source = tab.window as? ArkWindow, !canAcceptTabs(from: source) { return }
        tab.group = group
        insert([tab], at: index, activating: foreground ? tab : nil)
    }

    // A tab, a whole group or a whole window moves as one contiguous block.
    // Index is a gap in the original row, before the block is removed.
    private func insert(_ pages: [ArkWebView], at index: Int, activating page: ArkWebView?) {
        guard let first = pages.first else { return }
        var gap = index
        if let source = first.window as? ArkWindow, let start = source.tabs.firstIndex(of: first) {
            guard canAcceptTabs(from: source) else { return }
            let range = start..<(start + pages.count)
            if source === self {
                tabs.removeSubrange(range)
                gap -= min(pages.count, max(0, gap - start))
            } else {
                source.remove(range)
            }
        }
        for tab in pages where tab.window !== self {
            tab.frame = NSRect(x: BindingEdge.width, y: 0, width: strip.frame.width - BindingEdge.width, height: strip.frame.minY)
            tab.autoresizingMask = [.width, .height]
            tab.isHidden = true
            contentView!.addSubview(tab, positioned: .below, relativeTo: strip.edge)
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
        guard !isSwitchingProfile else { return }
        let destination = moveWindow ? self : owner.makeWindow(profile: profile)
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

    func canAcceptTabs(from source: ArkWindow) -> Bool {
        profile.id == source.profile.id && !isSwitchingProfile && !source.isSwitchingProfile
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
    static var panel: NSColor { dark ? NSColor(srgbRed: 60/255, green: 60/255, blue: 60/255, alpha: 1) : .white }
    static var text: NSColor { NSColor(white: dark ? 0.9 : 0.12, alpha: 1) }
    // Keep the stroke opaque so the joins with the strip stay the same weight.
    static var outline: NSColor { NSColor(white: dark ? 0.56 : 0.42, alpha: 1) }
    static var divider: NSColor { text.withAlphaComponent(dark ? 0.45 : 0.32) }
    static var hover: NSColor { text.withAlphaComponent(0.09) }
}

// Paint the tabs on a common surface. The concave corners extend into the
// adjacent tabs without overlapping their hit areas or clipping their icons.
private final class TabRow: NSView {
    static let sideInset: CGFloat = 3
    static let topInset: CGFloat = 6
    static let topRadius: CGFloat = 10
    static let bottomRadius: CGFloat = 12
    var buttons: [TabButton] = []
    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        needsDisplay = true
    }
    override func draw(_ dirtyRect: NSRect) {
        // Only the selected tab shares the toolbar's pattern and background.
        for (i, button) in buttons.enumerated() where button.frame.insetBy(dx: -Self.bottomRadius, dy: 0).intersects(dirtyRect) {
            let f = button.frame
            let x = f.minX + Self.sideInset, y = f.maxY - Self.topInset, right = f.maxX - Self.sideInset
            if button.active {
                let top = Self.topRadius, bottom = Self.bottomRadius
                let path = NSBezierPath()
                path.move(to: NSPoint(x: x - bottom, y: 0))
                path.appendArc(withCenter: NSPoint(x: x - bottom, y: bottom), radius: bottom, startAngle: -90, endAngle: 0, clockwise: false)
                path.appendArc(withCenter: NSPoint(x: x + top, y: y - top), radius: top, startAngle: 180, endAngle: 90, clockwise: true)
                path.appendArc(withCenter: NSPoint(x: right - top, y: y - top), radius: top, startAngle: 90, endAngle: 0, clockwise: true)
                path.appendArc(withCenter: NSPoint(x: right + bottom, y: bottom), radius: bottom, startAngle: 180, endAngle: 270, clockwise: false)
                TabColors.panel.setFill()
                path.fill()
                if let tile = button.host.profile.tile {
                    NSGraphicsContext.saveGraphicsState()
                    // Anchor the tile to the toolbar, independent of the scroll position.
                    NSGraphicsContext.current?.patternPhase = convert(NSPoint(x: BindingEdge.width, y: 0), from: button.host.strip)
                    NSGraphicsContext.current?.cgContext.setAlpha(0.6) // Match #top::before.
                    let scale = button.host.selected?.pageZoom ?? 1
                    if scale != 1, let image = tile.patternImage.copy() as? NSImage {
                        image.size = NSSize(width: image.size.width * scale, height: image.size.height * scale)
                        NSColor(patternImage: image).setFill()
                    } else {
                        tile.setFill()
                    }
                    path.fill()
                    NSGraphicsContext.restoreGraphicsState()
                }
                if !button.host.profile.hideOutline {
                    // Center the open ends on the one-point line at the base of the strip.
                    path.transform(using: AffineTransform(translationByX: 0, byY: 0.5))
                    TabColors.outline.setStroke()
                    path.stroke()
                }
            } else if button.hovered && !button.header {
                TabColors.hover.setFill()
                NSBezierPath(roundedRect: f.insetBy(dx: Self.sideInset, dy: Self.topInset), xRadius: Self.topRadius, yRadius: Self.topRadius).fill()
            }
            let next = i + 1 < buttons.count ? buttons[i + 1] : nil
            let groupBoundary = next != nil && button.group !== next?.group
            if groupBoundary || (!button.active && !button.hovered && !button.header && next?.active != true && next?.hovered != true) {
                let divider = groupBoundary ? TabColors.divider : TabColors.text.withAlphaComponent(0.105)
                divider.setFill()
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

// The small curve above Back overlaps the page without taking any clicks.
fileprivate final class BindingEdge: NSView {
    static let width: CGFloat = 10
    var color = NSColor(srgbRed: 17/255, green: 87/255, blue: 74/255, alpha: 1) {
        didSet { needsDisplay = true }
    }
    override func hitTest(_ point: NSPoint) -> NSView? { nil }
    override func draw(_ dirtyRect: NSRect) {
        let path = NSBezierPath()
        path.move(to: .zero)
        path.line(to: NSPoint(x: 0, y: bounds.height))
        path.line(to: NSPoint(x: bounds.width, y: bounds.height))
        path.curve(to: NSPoint(x: Self.width, y: bounds.height - 19),
                   controlPoint1: NSPoint(x: Self.width + 19/3, y: bounds.height),
                   controlPoint2: NSPoint(x: Self.width, y: bounds.height - 19/3))
        path.line(to: NSPoint(x: Self.width, y: 0))
        path.close()
        color.setFill()
        path.fill()
    }
}

private final class ProfileButton: HoverButton {
    private let labelFont = NSFont.systemFont(ofSize: 12, weight: .semibold)
    var name = "" { didSet { needsDisplay = true } }
    var labelWidth: CGFloat { min(100, ceil((name as NSString).size(withAttributes: [.font: labelFont]).width)) }
    var fillColor: NSColor? { didSet { needsDisplay = true } }

    override func draw(_ dirtyRect: NSRect) {
        if hovered || isHighlighted {
            NSColor.black.withAlphaComponent(0.12).setFill()
            NSBezierPath(roundedRect: bounds, xRadius: 9, yRadius: 9).fill()
        }
        let style = NSMutableParagraphStyle()
        style.lineBreakMode = .byTruncatingTail
        (name as NSString).draw(in: NSRect(x: 33, y: 8, width: labelWidth, height: 16),
                                withAttributes: [.font: labelFont, .foregroundColor: NSColor.white, .paragraphStyle: style])
        let dot = NSRect(x: 4, y: 4, width: 22, height: 22)
        (fillColor ?? NSColor.black.withAlphaComponent(0.2)).setFill()
        NSBezierPath(roundedRect: dot, xRadius: 8, yRadius: 8).fill()

        // Center the visible letter, excluding side bearings and space for descenders.
        guard let context = NSGraphicsContext.current?.cgContext else { return }
        let line = CTLineCreateWithAttributedString(attributedTitle)
        let ink = CTLineGetBoundsWithOptions(line, .useGlyphPathBounds)
        context.saveGState()
        context.translateBy(x: dot.midX, y: dot.midY)
        if isFlipped { context.scaleBy(x: 1, y: -1) }
        context.textMatrix = .identity
        context.textPosition = CGPoint(x: -ink.midX, y: -ink.midY)
        CTLineDraw(line, context)
        context.restoreGState()
    }
}

private class HoverButton: NSButton {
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
        if hovered || isHighlighted {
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
            if !active && host.profile.tile == nil { ink = ink.withAlphaComponent(0.84) }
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
        // A flat fade would leave a visible patch over a patterned background.
        if size.width > clip.width && !header && host.profile.tile != nil {
            let style = NSMutableParagraphStyle()
            style.lineBreakMode = .byTruncatingTail
            text.draw(in: NSRect(x: left, y: ceil((40 - size.height) / 2), width: clip.width, height: size.height),
                      withAttributes: [.font: labelFont, .foregroundColor: ink, .paragraphStyle: style])
            return
        }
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

private func iconButton(_ symbol: String, _ label: String, _ target: AnyObject, _ action: Selector) -> NSButton {
    let button = HoverButton(image: NSImage(systemSymbolName: symbol, accessibilityDescription: label)!, target: target, action: action)
    button.isBordered = false
    button.bezelStyle = .inline
    button.symbolConfiguration = .init(pointSize: 12, weight: .semibold)
    button.toolTip = label
    return button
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
    override func reflectScrolledClipView(_ clipView: NSClipView) {
        super.reflectScrolledClipView(clipView)
        if (window as? ArkWindow)?.profile.tile != nil { documentView?.needsDisplay = true }
    }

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
    private static let tabGap: CGFloat = 7
    fileprivate let edge = BindingEdge()
    private var bindingEnd: CGFloat = 121
    private static let incognitoIcon: NSImage? = {
        guard let url = Bundle.main.url(forResource: "Incognito", withExtension: "svg"),
              let icon = NSImage(contentsOf: url) else { return nil }
        icon.size = NSSize(width: 20, height: 20)
        icon.isTemplate = true
        return icon
    }()
    private let scroll = TabScrollView()
    private let row = TabRow()
    private var buttons: [TabButton] { row.buttons }
    private lazy var back = iconButton("chevron.left", "Scroll Tabs Left", self, #selector(scrollTabs(_:)))
    private lazy var forward = iconButton("chevron.right", "Scroll Tabs Right", self, #selector(scrollTabs(_:)))
    private let marker = NSBox()
    private var host: ArkWindow { window as! ArkWindow }
    private lazy var plus = iconButton("plus", "New Tab (⌘T)", self, #selector(createTab))
    private lazy var home: NSButton = {
        let button = HoverButton(title: "", target: self, action: #selector(goHome))
        button.isBordered = false
        button.image = Self.incognitoIcon
        button.imagePosition = .imageOnly
        button.imageScaling = .scaleProportionallyDown
        button.toolTip = "Home · Incognito"
        button.setAccessibilityLabel(button.toolTip)
        button.isHidden = true
        return button
    }()
    private lazy var ark: NSButton = {
        let button = HoverButton(title: "", target: self, action: #selector(goHome))
        button.isBordered = false
        if let url = Bundle.main.url(forResource: "Ark", withExtension: "svg"), let image = NSImage(contentsOf: url) {
            image.size = NSSize(width: 29, height: 29)
            button.image = image
            button.imagePosition = .imageOnly
        } else {
            button.title = "Ark"
        }
        button.toolTip = "Ark Home"
        button.setAccessibilityLabel(button.toolTip)
        return button
    }()
    private lazy var profile: ProfileButton = {
        let button = ProfileButton(title: "", target: self, action: #selector(switchProfile))
        button.isBordered = false
        return button
    }()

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
        addSubview(home)
        addSubview(ark)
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

    func updateZoom() {
        if host.profile.tile != nil { row.needsDisplay = true }
    }

    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        updateBinding()
    }

    private func updateBinding() {
        guard let window = window as? ArkWindow else { return }
        let dark = effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
        let profile = window.selected?.profilePreview ?? window.profile
        if let color = dark ? profile.bindingDark : profile.bindingLight { edge.color = color }
        needsDisplay = true
    }

    func updateControls() {
        updateBinding()
        needsLayout = true
        row.needsDisplay = true
        for button in buttons { button.needsDisplay = true }
        let name = host.profile.name ?? ""
        profile.isHidden = !host.profile.multiple || name.isEmpty
        ark.isHidden = !profile.isHidden
        profile.name = name
        let colors = host.selected?.profilePreview ?? host.profile
        profile.fillColor = colors.color
        let customInk: NSColor = colors.darkInk ? .black : .white
        let ink = profile.fillColor == nil ? NSColor.white : customInk
        profile.attributedTitle = NSAttributedString(string: String(name.prefix(1)).uppercased(),
                                                     attributes: [.foregroundColor: ink, .font: NSFont.systemFont(ofSize: 12, weight: .semibold)])
        profile.toolTip = "Switch profile · " + name
        profile.setAccessibilityLabel(profile.toolTip)
        home.isHidden = host.selected?.configuration.websiteDataStore.isPersistent != false
    }

    @objc private func createTab() { host.owner.addTab(in: host, from: host.selected) }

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
        let tile = host.profile.tile
        let base = NSColor(white: TabColors.dark ? 0.08 : 0.9, alpha: 1)
        (tile == nil ? TabColors.background : base).setFill()
        dirtyRect.fill()
        if let tile {
            // Offset the pattern behind the inactive tabs from the selected surface.
            NSGraphicsContext.current?.patternPhase = NSPoint(x: BindingEdge.width + 8, y: 0)
            tile.setFill()
            dirtyRect.fill(using: .sourceOver)
        }
        // The selected tab paints over this line, even when the row scrolls.
        if !host.profile.hideOutline {
            TabColors.outline.setFill()
            NSRect(x: 0, y: 0, width: bounds.width, height: 1).fill()
        }

        // The upper curves share a center. The lower curves share a radius and meet the toolbar at the same height.
        let x = bindingEnd + Self.tabGap + TabRow.sideInset - TabRow.topInset
        let h = bounds.height, top = TabRow.topRadius + TabRow.topInset, bottom = TabRow.bottomRadius
        let path = NSBezierPath()
        path.move(to: .zero)
        path.line(to: NSPoint(x: 0, y: h))
        path.appendArc(withCenter: NSPoint(x: x + top, y: h - top), radius: top, startAngle: 90, endAngle: 180, clockwise: false)
        path.appendArc(withCenter: NSPoint(x: x - bottom, y: bottom), radius: bottom, startAngle: 0, endAngle: -90, clockwise: true)
        path.close()
        edge.color.setFill()
        path.fill()
    }

    override func layout() {
        super.layout()
        let start: CGFloat = window?.styleMask.contains(.fullScreen) == true ? 12 : 81
        ark.frame = NSRect(x: start, y: 5, width: 29, height: 30)
        profile.frame = NSRect(x: start - 4, y: 5, width: 37 + profile.labelWidth, height: 30)
        bindingEnd = profile.isHidden ? ark.frame.maxX + 11 : profile.frame.maxX + 9
        needsDisplay = true
        home.frame = NSRect(x: bindingEnd + Self.tabGap, y: 5, width: 30, height: 30)
        // Each tab owns half of the 6pt gap on either side. Leave space at
        // the trailing edge for the plus button and a window drag target.
        let left = home.isHidden ? home.frame.minX : home.frame.maxX + 3
        let available = max(0, bounds.width - left - 85)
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
            if let target, target.canAcceptTabs(from: source) {
                let (index, join) = target.strip.indicate(screen, wholeGroup: group != nil)
                if e.type == .leftMouseUp {
                    if let group { source.moveGroup(group, to: target, at: index) }
                    else { target.insert(tab, at: index, group: join) }
                    target.makeKeyAndOrderFront(nil)
                }
            } else if target == nil, e.type == .leftMouseUp {
                source.moveToWindow(tab, wholeGroup: group != nil, at: screen)
            }
            if e.type == .leftMouseUp { return }
        }
    }
}
