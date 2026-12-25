import Foundation
import Testing
import ClaudioCore

@Suite struct TaskNotificationTests {
    @Test func decodesTheServersList() throws {
        let data = Data("""
        [{"id":12,"task_id":867,"app":"daisolar-chat","machine":"pc","title":"Daisolar Chat",
          "body":"0.9.2 is ready.","links":[{"url":"https://files.chiq.me/files/install.html","label":"Install"},
          {"url":"https://files.chiq.me/files/notes.html"}],"failed":false,"status":"attached",
          "created_at":"2026-12-25T13:02:11.512-06:00"},
         {"id":13,"app":"","machine":"mac","title":"T","body":"B","links":[],"failed":true,
          "status":"undelivered","created_at":"2026-12-25T13:05:00Z"}]
        """.utf8)
        let list = try JSON.decoder.decode([TaskNotification].self, from: data)
        #expect(list.map(\.id) == [12, 13])
        #expect(list[0].taskId == 867)
        #expect(list[0].body == "0.9.2 is ready.")
        #expect(list[0].links.map(\.title) == ["Install", "files.chiq.me"])
        #expect(list[0].links[0].destination == URL(string: "https://files.chiq.me/files/install.html"))
        #expect(list[0].note == nil)
        #expect(list[1].taskId == nil)
        #expect(list[1].note == "Failed, not delivered")
    }

    @Test func namesLinksWithoutALabel() {
        #expect(NotificationLink(url: "itms-services://?action=download-manifest&url=https://x/m.plist").title == "Install")
        #expect(NotificationLink(url: "https://x/a", label: "").title == "x")
        #expect(NotificationLink(url: "junk").title == "junk")
        #expect(NotificationLink(url: "file:///tmp/a").destination == nil)
    }

    @Test func routeNamesTheTask() {
        let base = URL(string: "http://pc:4610")!
        #expect(APIRoutes.taskNotifications(base, id: 867).absoluteString == "http://pc:4610/api/tasks/867/notifications")
    }
}
