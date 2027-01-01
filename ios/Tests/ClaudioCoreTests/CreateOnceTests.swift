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

/// T14: the server refuses a second fix task and sends the open one.
@Test func aFixTaskNamesWhatItFixes() throws {
    let stuck = ClaudioTask(id: 9, app: "alpha", prompt: "p", status: "needs_review")
    let request = try #require(FixProblemSheetModel.request(instructions: "", for: stuck))
    #expect(request.fixesTaskId == 9)
    #expect(request.sourceTaskId == 9)
    #expect(String(decoding: try JSON.encoder.encode(request), as: UTF8.self).contains(#""fixes_task_id":9"#))
    let refusal = TransitionRefusal.decode(Data("""
    {"error":"task #12 already fixes this problem","code":"fix_exists","task":{"id":12,"app":"alpha",
     "prompt":"p","status":"queued","created_at":"2026-12-24T12:00:00Z"}}
    """.utf8))
    #expect(refusal?.code == TransitionRefusal.fixExists)
    #expect(refusal?.task?.id == 12)
}
