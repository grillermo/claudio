import SwiftUI

// xtool builds the app from the library product; this is its entry point.
@main
struct ClaudioApp: App {
    var body: some Scene {
        WindowGroup { ClaudioRootView() }
    }
}
