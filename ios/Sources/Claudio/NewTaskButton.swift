import SwiftUI
import ClaudioCore

extension View {
    /// Presents VoiceTaskSheet while `isPresented` is true. Sending runs asynchronously in
    /// `InboxStore`, so the sheet closes as soon as the app is known without navigating away.
    func newTaskSheet(isPresented: Binding<Bool>) -> some View {
        sheet(isPresented: isPresented) {
            VoiceTaskSheet()
        }
    }
}
