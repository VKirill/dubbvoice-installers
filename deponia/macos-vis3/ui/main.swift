import AppKit
import Foundation

struct ManifestMeta: Decodable {
    let gameTitle: String
    let version: String
    let totalDubbedClips: Int
    let totalVideos: Int
}

final class Installer: NSObject, NSApplicationDelegate, NSWindowDelegate {
    private let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 660, height: 420),
                                  styleMask: [.titled, .closable, .miniaturizable], backing: .buffered, defer: false)
    private let root = NSTextField()
    private let message = NSTextField(wrappingLabelWithString: "")
    private let progress = NSProgressIndicator()
    private let engine = Bundle.main.executableURL!.deletingLastPathComponent().appendingPathComponent("dub-core")
    private var running = false
    private var buttons = [NSButton]()

    private func loadMeta() -> ManifestMeta {
        if let url = Bundle.main.url(forResource: "installer_manifest", withExtension: "json"),
           let data = try? Data(contentsOf: url),
           let meta = try? JSONDecoder().decode(ManifestMeta.self, from: data) {
            return meta
        }
        return ManifestMeta(gameTitle: "Deponia", version: "1.0", totalDubbedClips: 0, totalVideos: 0)
    }

    private func add(_ view: NSView, _ x: Int, _ y: Int, _ w: Int, _ h: Int) {
        view.frame = NSRect(x: x, y: y, width: w, height: h)
        window.contentView!.addSubview(view)
    }
    private func label(_ text: String, _ size: CGFloat, _ weight: NSFont.Weight,
                       _ color: NSColor, _ x: Int, _ y: Int, _ width: Int) {
        let field = NSTextField(labelWithString: text)
        field.font = NSFont.systemFont(ofSize: size, weight: weight)
        field.textColor = color
        add(field, x, y, width, Int(size * 1.45))
    }
    private func button(_ title: String, _ action: Selector, _ x: Int, _ y: Int, _ width: Int) {
        let b = NSButton(title: title, target: self, action: action)
        b.bezelStyle = .rounded
        b.controlSize = .large
        buttons.append(b)
        add(b, x, y, width, 38)
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        let meta = loadMeta()
        window.title = "DUBBVOICE  ·  \(meta.gameTitle)"
        window.delegate = self
        window.appearance = NSAppearance(named: .darkAqua)
        window.backgroundColor = NSColor(srgbRed: 0.095, green: 0.10, blue: 0.16, alpha: 1)

        let art = NSImageView()
        art.image = Bundle.main.image(forResource: "voxy_avatar")
        NSApp.applicationIconImage = art.image
        art.imageScaling = .scaleProportionallyUpOrDown
        add(art, 505, 290, 125, 120)

        label("DUBBVOICE    /    macOS  ·  Steam", 13, .bold, .systemTeal, 30, 372, 455)
        label(meta.gameTitle, 27, .bold, .labelColor, 29, 325, 465)
        label("Русская озвучка \(meta.version)  ·  \(meta.totalDubbedClips) реплик  ·  \(meta.totalVideos) роликов", 12, .regular, .secondaryLabelColor, 31, 298, 465)
        label("Папка игры в Steam или приложение .app", 14, .semibold, .labelColor, 31, 248, 465)

        root.placeholderString = "Выберите папку \(meta.gameTitle) или .app"
        root.lineBreakMode = .byTruncatingMiddle
        root.cell?.isScrollable = true
        root.controlSize = .large
        add(root, 32, 210, 462, 30)
        button("Выбрать…", #selector(browse), 501, 204, 135)

        label("Перед установкой закройте игру. Оригинальные файлы сохраняются в _RuDubBackup.", 13, .regular, .secondaryLabelColor, 31, 174, 604)

        progress.isIndeterminate = false
        add(progress, 32, 138, 596, 16)

        message.stringValue = "Выберите папку игры и нажмите «Проверить» или «Установить озвучку»."
        message.maximumNumberOfLines = 3
        add(message, 31, 78, 598, 50)

        button("Проверить", #selector(verify), 25, 22, 126)
        button("Вернуть оригинал", #selector(restore), 158, 22, 197)
        button("Установить озвучку", #selector(install), 364, 22, 272)
        buttons.last?.bezelColor = .systemIndigo

        let menu = NSMenu()
        let main = NSMenu()
        main.addItem(withTitle: "Завершить установщик", action: #selector(NSApp.terminate(_:)), keyEquivalent: "q")
        menu.addItem(withTitle: "DUBBVOICE", action: nil, keyEquivalent: "").submenu = main
        let edit = NSMenu(title: "Правка")
        edit.addItem(withTitle: "Копировать", action: #selector(NSText.copy(_:)), keyEquivalent: "c")
        edit.addItem(withTitle: "Вставить", action: #selector(NSText.paste(_:)), keyEquivalent: "v")
        edit.addItem(withTitle: "Выделить всё", action: #selector(NSText.selectAll(_:)), keyEquivalent: "a")
        menu.addItem(withTitle: "Правка", action: nil, keyEquivalent: "").submenu = edit
        NSApp.mainMenu = menu

        window.center()
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
        run("find")
    }

    @objc func browse() {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = true
        panel.allowedContentTypes = [.folder, .applicationBundle]
        panel.prompt = "Выбрать"
        if panel.runModal() == .OK { root.stringValue = panel.url?.path ?? "" }
    }
    @objc func verify() { run("verify") }
    @objc func restore() { run("restore") }
    @objc func install() { run("install") }

    func windowShouldClose(_ sender: NSWindow) -> Bool { !running }
    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        running ? .terminateCancel : .terminateNow
    }
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }

    private func busy(_ value: Bool) {
        running = value
        buttons.forEach { $0.isEnabled = !value }
        root.isEnabled = !value
    }

    private func run(_ action: String) {
        guard !running else { return }
        let find = action == "find"
        if !find && !root.stringValue.hasPrefix("/") {
            message.stringValue = "Выберите папку с игрой."
            return
        }
        busy(true)
        progress.doubleValue = 0
        let child = Process()
        child.executableURL = engine
        child.arguments = find ? [action] : [action, root.stringValue]
        let pipe = Pipe()
        child.standardOutput = pipe
        child.standardError = pipe
        do { try child.run() } catch {
            busy(false)
            message.stringValue = error.localizedDescription
            return
        }
        Task { @MainActor in
            var last = ""
            do {
                for try await line in pipe.fileHandleForReading.bytes.lines {
                    last = line
                    if find { continue }
                    let fields = line.split(separator: "\t", maxSplits: 1)
                    if fields.count == 2, let percent = Double(fields[0]) {
                        progress.doubleValue = percent
                        message.stringValue = String(fields[1])
                    } else {
                        message.stringValue = line
                    }
                }
            } catch { last = error.localizedDescription }
            child.waitUntilExit()
            busy(false)
            if child.terminationStatus != 0 {
                message.stringValue = last.isEmpty ? "Не удалось завершить операцию." : last
                message.toolTip = message.stringValue
            } else if find && !last.isEmpty {
                root.stringValue = last
            }
        }
    }
}

let app = NSApplication.shared
let delegate = Installer()
app.setActivationPolicy(.regular)
app.delegate = delegate
app.run()
