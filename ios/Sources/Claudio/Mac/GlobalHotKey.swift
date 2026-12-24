#if os(macOS)
import Carbon.HIToolbox
import ClaudioCore

/// One system-wide hotkey through Carbon's RegisterEventHotKey, which needs no Accessibility
/// permission (unlike an NSEvent global monitor). The app delegate registers the stored spec at
/// launch; Settings › New Task hotkey replaces it.
@MainActor
final class GlobalHotKey {
    static let shared = GlobalHotKey()
    var onPress: () -> Void = {}
    private var hotKey: EventHotKeyRef?
    private var handler: EventHandlerRef?
    /// The spec registered now; nil when none is (never registered, or the last one failed).
    private(set) var current: HotKeySpec?

    /// The spec Settings stored, or ⌃⌥Space.
    static var storedSpec: HotKeySpec? {
        HotKeySpec(parsing: UserDefaults.standard.string(forKey: HotKeySpec.storageKey) ?? HotKeySpec.defaultStored)
    }

    /// Registers `spec`, replacing the previous one. Returns false when another app owns the
    /// combination; the previous one is then registered again so the hotkey keeps working.
    @discardableResult
    func register(_ spec: HotKeySpec) -> Bool {
        if spec == current { return true }
        installHandlerIfNeeded()
        let previous = current
        unregister()
        if registerCarbon(spec) {
            current = spec
            return true
        }
        if let previous, registerCarbon(previous) { current = previous }
        return false
    }

    func unregister() {
        if let hotKey { UnregisterEventHotKey(hotKey) }
        hotKey = nil
        current = nil
    }

    private func registerCarbon(_ spec: HotKeySpec) -> Bool {
        let id = EventHotKeyID(signature: OSType(0x434C_4155), id: 1) // 'CLAU'
        var ref: EventHotKeyRef?
        let status = RegisterEventHotKey(spec.keyCode, spec.carbonModifiers, id, GetApplicationEventTarget(), 0, &ref)
        guard status == noErr, let ref else { return false }
        hotKey = ref
        return true
    }

    private func installHandlerIfNeeded() {
        guard handler == nil else { return }
        var type = EventTypeSpec(eventClass: OSType(kEventClassKeyboard), eventKind: UInt32(kEventHotKeyPressed))
        // A C callback: it cannot capture, so it goes through the shared instance.
        InstallEventHandler(GetApplicationEventTarget(), { _, _, _ in
            Task { @MainActor in GlobalHotKey.shared.onPress() }
            return noErr
        }, 1, &type, nil, &handler)
    }
}
#endif
