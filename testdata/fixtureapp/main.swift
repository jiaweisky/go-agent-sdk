import AppKit

let statePath = ProcessInfo.processInfo.environment["FIXTURE_STATE"] ?? ""

let arguments = CommandLine.arguments
let sameTitle = arguments.contains("--same-title")
var windowTitle = "Computer Fixture"
if let index = arguments.firstIndex(of: "--title"), index + 1 < arguments.count {
    windowTitle = arguments[index + 1]
}

func record(_ key: String) {
    guard !statePath.isEmpty else { return }

    let line = key + "\n"
    if let handle = FileHandle(forWritingAtPath: statePath) {
        handle.seekToEndOfFile()
        handle.write(line.data(using: .utf8)!)
        handle.closeFile()
    } else {
        try? line.write(toFile: statePath, atomically: true, encoding: .utf8)
    }
}

final class AppDelegate: NSObject, NSApplicationDelegate {
    var window: NSWindow!
    var captcha: CaptchaController!
    var iconCaptcha: IconCaptchaController!

    func applicationDidFinishLaunching(_ notification: Notification) {
        let rect = NSRect(x: 120, y: 120, width: 480, height: 320)
        window = NSWindow(contentRect: rect, styleMask: [.titled, .closable, .miniaturizable],
                          backing: .buffered, defer: false)
        window.title = windowTitle

        let content = NSView(frame: rect)
        window.contentView = content

        let name = NSTextField(frame: NSRect(x: 20, y: 260, width: 240, height: 24))
        name.placeholderString = "Name"
        name.setAccessibilityIdentifier("nameField")
        content.addSubview(name)

        let save = NSButton(frame: NSRect(x: 20, y: 220, width: 100, height: 32))
        save.title = "Save"
        save.setAccessibilityIdentifier("saveButton")
        save.target = self
        save.action = #selector(savePressed)
        content.addSubview(save)

        let danger = NSButton(frame: NSRect(x: 140, y: 220, width: 120, height: 32))
        danger.title = "Delete"
        danger.setAccessibilityIdentifier("dangerButton")
        danger.target = self
        danger.action = #selector(dangerPressed)
        content.addSubview(danger)

        let captchaButton = NSButton(frame: NSRect(x: 280, y: 180, width: 120, height: 32))
        captchaButton.title = "Captcha"
        captchaButton.setAccessibilityIdentifier("captchaButton")
        captchaButton.target = self
        captchaButton.action = #selector(captchaPressed)
        content.addSubview(captchaButton)

        let rightClick = RightClickButton(frame: NSRect(x: 280, y: 260, width: 140, height: 32))
        rightClick.title = "Right Click"
        rightClick.setAccessibilityIdentifier("rightClickButton")
        content.addSubview(rightClick)

        let canvas = CanvasView(frame: NSRect(x: 20, y: 40, width: 440, height: 150))
        canvas.setAccessibilityIdentifier("canvas")
        canvas.wantsLayer = true
        canvas.layer?.backgroundColor = NSColor.systemBlue.cgColor
        content.addSubview(canvas)

        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)

        captcha = CaptchaController(title: sameTitle ? windowTitle : "请完成拼图验证")
        iconCaptcha = IconCaptchaController()

        if CommandLine.arguments.contains("--captcha") {
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.2) {
                self.captcha.show()
            }
        }

        if CommandLine.arguments.contains("--icon-captcha") {
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.2) {
                self.iconCaptcha.show()
            }
        }
    }

    @objc func captchaPressed() {
        captcha.show()
    }

    @objc func savePressed() {
        record("save")
    }

    @objc func dangerPressed() {
        record("danger")
    }
}

final class RightClickButton: NSButton {
    override func rightMouseDown(with event: NSEvent) {
        record("right")
    }
}

final class CanvasView: NSView {
    override func isAccessibilityElement() -> Bool {
        return true
    }

    override func accessibilityRole() -> NSAccessibility.Role? {
        return .group
    }

    override func accessibilityLabel() -> String? {
        return "Canvas"
    }
}

final class CaptchaPhotoView: NSView {
    let pieceSize = NSSize(width: 44, height: 44)

    override init(frame: NSRect) {
        super.init(frame: frame)
        setAccessibilityElement(true)
        setAccessibilityRole(.group)
        setAccessibilityLabel("Puzzle Photo")
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }
    var pieceStart: CGFloat = 24
    var pieceX: CGFloat = 24
    var gapX: CGFloat = 240

    override func draw(_ dirtyRect: NSRect) {
        let gradient = NSGradient(colors: [
            NSColor(calibratedRed: 0.95, green: 0.58, blue: 0.15, alpha: 1),
            NSColor(calibratedRed: 0.10, green: 0.35, blue: 0.78, alpha: 1),
        ])!
        gradient.draw(in: bounds, angle: 35)

        for i in 0..<14 {
            NSColor(calibratedHue: CGFloat(i) / 14, saturation: 0.85, brightness: 0.55, alpha: 0.7).setFill()
            let x = CGFloat((i * 73) % max(1, Int(bounds.width)))
            let y = CGFloat((i * 41) % max(1, Int(bounds.height)))
            NSBezierPath(ovalIn: NSRect(x: x, y: y, width: 70, height: 50)).fill()
        }

        let midY = (bounds.height - pieceSize.height) / 2

        NSColor(white: 1, alpha: 0.78).setFill()
        planePath(origin: NSPoint(x: gapX, y: midY)).fill()

        NSColor.white.setFill()
        planePath(origin: NSPoint(x: pieceX, y: midY)).fill()
        NSColor.white.setStroke()
        planePath(origin: NSPoint(x: pieceX, y: midY)).stroke()
    }

    func planePath(origin: NSPoint) -> NSBezierPath {
        let w = pieceSize.width
        let h = pieceSize.height
        let path = NSBezierPath()
        path.move(to: NSPoint(x: origin.x, y: origin.y + h * 0.45))
        path.line(to: NSPoint(x: origin.x + w * 0.55, y: origin.y + h * 0.78))
        path.line(to: NSPoint(x: origin.x + w, y: origin.y + h * 0.55))
        path.line(to: NSPoint(x: origin.x + w * 0.72, y: origin.y + h * 0.34))
        path.line(to: NSPoint(x: origin.x + w * 0.58, y: origin.y))
        path.line(to: NSPoint(x: origin.x + w * 0.35, y: origin.y + h * 0.18))
        path.line(to: NSPoint(x: origin.x + w * 0.18, y: origin.y + h * 0.32))
        path.close()
        return path
    }

    override func isAccessibilityElement() -> Bool { return true }
    override func accessibilityRole() -> NSAccessibility.Role? { return .group }
    override func accessibilityLabel() -> String? { return "Puzzle Photo" }
}

final class CaptchaTrackView: NSView {
    weak var photo: CaptchaPhotoView?
    let thumbSize = NSSize(width: 48, height: 24)

    override init(frame: NSRect) {
        super.init(frame: frame)
        setAccessibilityElement(true)
        setAccessibilityRole(.group)
        setAccessibilityLabel("Slider Track")
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }
    var thumbX: CGFloat = 0
    var dragging = false
    var startMouseX: CGFloat = 0
    var startThumbX: CGFloat = 0
    var onVerify: ((Bool) -> Void)?

    override func draw(_ dirtyRect: NSRect) {
        NSColor(white: 0.94, alpha: 1).setFill()
        NSBezierPath(roundedRect: bounds, xRadius: bounds.height / 2, yRadius: bounds.height / 2).fill()

        let thumbRect = NSRect(x: thumbX, y: 0, width: thumbSize.width, height: bounds.height)
        NSColor(calibratedRed: 0.18, green: 0.50, blue: 0.95, alpha: 1).setFill()
        NSBezierPath(roundedRect: thumbRect, xRadius: bounds.height / 2, yRadius: bounds.height / 2).fill()

        NSColor.white.setStroke()
        let centerX = thumbRect.midX
        let centerY = bounds.midY
        let chevron = NSBezierPath()
        chevron.move(to: NSPoint(x: centerX - 8, y: centerY - 5))
        chevron.line(to: NSPoint(x: centerX - 3, y: centerY))
        chevron.line(to: NSPoint(x: centerX - 8, y: centerY + 5))
        chevron.move(to: NSPoint(x: centerX, y: centerY - 5))
        chevron.line(to: NSPoint(x: centerX + 5, y: centerY))
        chevron.line(to: NSPoint(x: centerX, y: centerY + 5))
        chevron.lineWidth = 1.5
        chevron.stroke()
    }

    override func mouseDown(with event: NSEvent) {
        record("slider-track")

        let point = convert(event.locationInWindow, from: nil)
        guard point.x >= thumbX && point.x <= thumbX + thumbSize.width else { return }
        dragging = true
        startMouseX = point.x
        startThumbX = thumbX
    }

    override func mouseDragged(with event: NSEvent) {
        guard dragging else { return }
        let point = convert(event.locationInWindow, from: nil)
        let maxX = bounds.width - thumbSize.width
        thumbX = max(0, min(maxX, startThumbX + (point.x - startMouseX)))
        updatePiece()
        needsDisplay = true
    }

    override func mouseUp(with event: NSEvent) {
        guard dragging else { return }
        dragging = false
        guard let photo = photo else { return }
        onVerify?(abs(photo.pieceX - photo.gapX) <= 12)
    }

    func updatePiece() {
        guard let photo = photo else { return }
        let thumbTravel = bounds.width - thumbSize.width
        let pieceTravel = photo.bounds.width - photo.pieceSize.width
        guard thumbTravel > 0 else { return }
        photo.pieceX = photo.pieceStart + (thumbX / thumbTravel) * pieceTravel
        photo.needsDisplay = true
    }

    override func isAccessibilityElement() -> Bool { return true }
    override func accessibilityRole() -> NSAccessibility.Role? { return .group }
    override func accessibilityLabel() -> String? { return "Slider Track" }
}

final class CaptchaController: NSObject {
    let window: NSWindow
    let photo: CaptchaPhotoView
    let track: CaptchaTrackView
    let message: NSTextField
    var resetWorkItem: DispatchWorkItem?

    init(title: String = "请完成拼图验证") {
        let rect = NSRect(x: 260, y: 200, width: 420, height: 320)
        window = NSWindow(contentRect: rect, styleMask: [.titled, .closable],
                          backing: .buffered, defer: false)
        window.title = title

        let content = NSView(frame: rect)
        window.contentView = content

        let title = NSTextField(labelWithString: "请完成拼图验证")
        title.frame = NSRect(x: 30, y: 278, width: 300, height: 24)
        title.font = NSFont.boldSystemFont(ofSize: 16)
        content.addSubview(title)

        photo = CaptchaPhotoView(frame: NSRect(x: 30, y: 88, width: 360, height: 180))
        content.addSubview(photo)

        track = CaptchaTrackView(frame: NSRect(x: 30, y: 48, width: 360, height: 26))
        track.photo = photo
        content.addSubview(track)

        message = NSTextField(labelWithString: "")
        message.frame = NSRect(x: 30, y: 20, width: 360, height: 20)
        message.alignment = .center
        message.textColor = .systemRed
        message.isHidden = true
        content.addSubview(message)

        super.init()

        track.onVerify = { [weak self] ok in
            self?.verified(ok)
        }
        reset()
    }

    func show() {
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
    }

    func reset() {
        resetWorkItem?.cancel()
        message.isHidden = true
        track.thumbX = 0
        photo.pieceStart = 24
        photo.pieceX = photo.pieceStart
        let maxGap = photo.bounds.width - photo.pieceSize.width - 24
        photo.gapX = maxGap * 0.72
        track.needsDisplay = true
        photo.needsDisplay = true
    }

    func verified(_ ok: Bool) {
        if ok {
            window.orderOut(nil)
            return
        }

        message.stringValue = "验证拒绝 (-1204)"
        message.isHidden = false

        let item = DispatchWorkItem { [weak self] in
            self?.reset()
        }
        resetWorkItem = item
        DispatchQueue.main.asyncAfter(deadline: .now() + 2.0, execute: item)
    }
}

final class IconSequenceView: NSView {
    let symbols = ["flame.fill", "crown.fill", "building.columns.fill"]

    override init(frame: NSRect) {
        super.init(frame: frame)
        setAccessibilityElement(true)
        setAccessibilityRole(.group)
        setAccessibilityLabel("Icon Sequence")
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func draw(_ dirtyRect: NSRect) {
        for (index, name) in symbols.enumerated() {
            let rect = NSRect(x: CGFloat(index) * 40 + 2, y: 2, width: 28, height: 28)
            drawSymbol(name, in: rect)
        }
    }

    func drawSymbol(_ name: String, in rect: NSRect) {
        guard let image = NSImage(systemSymbolName: name, accessibilityDescription: nil) else { return }
        image.draw(in: rect)
    }
}

final class IconCaptchaView: NSView {
    struct Item {
        let name: String
        let rect: NSRect
        let correct: Bool
    }

    let items: [Item] = [
        Item(name: "suitcase.fill", rect: NSRect(x: 30, y: 150, width: 56, height: 56), correct: false),
        Item(name: "crown.fill", rect: NSRect(x: 130, y: 150, width: 56, height: 56), correct: true),
        Item(name: "chart.line.uptrend.xyaxis", rect: NSRect(x: 330, y: 150, width: 56, height: 56), correct: false),
        Item(name: "bubble.left.fill", rect: NSRect(x: 60, y: 50, width: 56, height: 56), correct: false),
        Item(name: "building.columns.fill", rect: NSRect(x: 210, y: 50, width: 56, height: 56), correct: true),
        Item(name: "flame.fill", rect: NSRect(x: 380, y: 50, width: 56, height: 56), correct: true),
    ]

    var selected: [Int] = []
    var onConfirm: (([Int]) -> Void)?
    var onSelectionChanged: (([Int]) -> Void)?

    override init(frame: NSRect) {
        super.init(frame: frame)
        setAccessibilityElement(true)
        setAccessibilityRole(.group)
        setAccessibilityLabel("Puzzle Icons")
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func draw(_ dirtyRect: NSRect) {
        let gradient = NSGradient(colors: [
            NSColor(calibratedRed: 0.20, green: 0.45, blue: 0.80, alpha: 1),
            NSColor(calibratedRed: 0.85, green: 0.65, blue: 0.25, alpha: 1),
        ])!
        gradient.draw(in: bounds, angle: 20)

        for (_, item) in items.enumerated() {
            let halo = item.rect.insetBy(dx: -8, dy: -8)
            NSColor(white: 1, alpha: 0.80).setFill()
            NSBezierPath(roundedRect: halo, xRadius: 18, yRadius: 18).fill()

            guard let image = NSImage(systemSymbolName: item.name, accessibilityDescription: nil) else { continue }
            image.draw(in: item.rect)
        }

        for (position, index) in selected.enumerated() {
            let halo = items[index].rect.insetBy(dx: -8, dy: -8)
            let center = NSPoint(x: halo.maxX - 4, y: halo.midY - 2)

            NSColor(white: 0, alpha: 0.22).setFill()
            NSBezierPath(ovalIn: NSRect(x: center.x - 20, y: center.y - 20, width: 40, height: 40)).fill()

            NSColor(calibratedRed: 0.18, green: 0.75, blue: 0.35, alpha: 1).setFill()
            let badge = NSRect(x: center.x - 15, y: center.y - 15, width: 30, height: 30)
            NSBezierPath(ovalIn: badge).fill()

            NSColor.white.setStroke()
            let ring = NSBezierPath(ovalIn: badge.insetBy(dx: 1.5, dy: 1.5))
            ring.lineWidth = 2
            ring.stroke()

            let number = "\(position + 1)"
            let attributes: [NSAttributedString.Key: Any] = [
                .font: NSFont.systemFont(ofSize: 17, weight: .bold),
                .foregroundColor: NSColor.white,
            ]
            let size = number.size(withAttributes: attributes)
            number.draw(at: NSPoint(x: center.x - size.width / 2, y: center.y - size.height / 2),
                        withAttributes: attributes)
        }
    }

    override func mouseDown(with event: NSEvent) {
        let point = convert(event.locationInWindow, from: nil)
        for (index, item) in items.enumerated() where item.rect.insetBy(dx: -8, dy: -8).contains(point) {
            if let position = selected.firstIndex(of: index) {
                selected.remove(at: position)
            } else {
                selected.append(index)
            }

            needsDisplay = true
            onSelectionChanged?(selected)
            return
        }
    }

    func reset() {
        selected = []
        needsDisplay = true
        onSelectionChanged?(selected)
    }
}

final class IconCaptchaController: NSObject {
    let window: NSWindow
    let sequence: IconSequenceView
    let puzzle: IconCaptchaView
    let message: NSTextField

    override init() {
        let rect = NSRect(x: 280, y: 180, width: 520, height: 432)
        window = NSWindow(contentRect: rect, styleMask: [.titled, .closable],
                          backing: .buffered, defer: false)
        window.title = "示例应用"

        let content = NSView(frame: NSRect(x: 0, y: 0, width: 520, height: 400))
        window.contentView = content

        let title = NSTextField(labelWithString: "再次点击图标可取消重选")
        title.frame = NSRect(x: 30, y: 370, width: 300, height: 24)
        title.font = NSFont.boldSystemFont(ofSize: 16)
        content.addSubview(title)

        sequence = IconSequenceView(frame: NSRect(x: 30, y: 330, width: 140, height: 32))
        content.addSubview(sequence)

        puzzle = IconCaptchaView(frame: NSRect(x: 30, y: 90, width: 460, height: 220))
        content.addSubview(puzzle)

        message = NSTextField(labelWithString: "")
        message.frame = NSRect(x: 30, y: 42, width: 460, height: 22)
        message.font = NSFont.boldSystemFont(ofSize: 16)
        message.alignment = .center
        message.textColor = .systemRed
        message.isHidden = true
        content.addSubview(message)

        let confirm = NSButton(frame: NSRect(x: 30, y: 30, width: 460, height: 40))
        confirm.attributedTitle = NSAttributedString(string: "确认", attributes: [
            .foregroundColor: NSColor.white,
            .font: NSFont.systemFont(ofSize: 16, weight: .medium),
        ])
        confirm.isBordered = false
        confirm.wantsLayer = true
        confirm.layer?.backgroundColor = NSColor(calibratedRed: 0.12, green: 0.46, blue: 0.98, alpha: 1).cgColor
        confirm.layer?.cornerRadius = 6
        confirm.setAccessibilityIdentifier("confirmIcons")
        content.addSubview(confirm)

        super.init()

        confirm.target = self
        confirm.action = #selector(confirmPressed)

        puzzle.onConfirm = { [weak self] selected in
            self?.confirmed(selected)
        }
    }

    func show() {
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
    }

    @objc func confirmPressed() {
        confirmed(puzzle.selected)
    }

    func confirmed(_ selected: [Int]) {
        let correct = [5, 1, 4]
        if selected == correct {
            window.orderOut(nil)
            return
        }

        message.stringValue = "验证失败"
        message.isHidden = false
        puzzle.reset()

        DispatchQueue.main.asyncAfter(deadline: .now() + 1.2) { [weak self] in
            self?.message.isHidden = true
        }
    }
}

let app = NSApplication.shared
let delegate = AppDelegate()
app.delegate = delegate
app.setActivationPolicy(.regular)
app.run()
