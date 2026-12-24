import Foundation
import Testing
import ClaudioCore

/// T8: the reply to a create is lost and the user taps Retry.
@Test func aRetryIsTheSameRequest() throws {
    var once = CreateOnce()
    let first = once.stamp(CreateTaskRequest(app: "alpha", prompt: "go"))
    let retry = once.stamp(CreateTaskRequest(app: "alpha", prompt: "go"))
    #expect(first.clientKey?.isEmpty == false)
    #expect(retry == first)
    let body = String(decoding: try JSON.encoder.encode(retry), as: UTF8.self)
    #expect(body.contains(#""client_key":"#))
}

/// E3: another app, or other text, is another task.
@Test func aChangedRequestGetsANewKey() {
    var once = CreateOnce()
    let first = once.stamp(CreateTaskRequest(app: "alpha", prompt: "go"))
    #expect(once.stamp(CreateTaskRequest(app: "beta", prompt: "go")).clientKey != first.clientKey)
    let second = once.stamp(CreateTaskRequest(app: "alpha", prompt: "go"))
    #expect(once.stamp(CreateTaskRequest(app: "alpha", prompt: "stop")).clientKey != second.clientKey)
}
