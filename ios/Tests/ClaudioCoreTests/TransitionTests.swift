import Foundation
import Testing
import ClaudioCore

@Test func transitionRoute() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.transition(base, id: 189, trigger: "move_to_draft").absoluteString
        == "http://192.168.1.1:4610/api/tasks/189/transitions/move_to_draft")
}

@Test func transitionBodyNamesTheUserActor() throws {
    let data = try JSON.encoder.encode(TransitionRequest())
    let text = try #require(String(data: data, encoding: .utf8))
    #expect(text.contains("\"actor\":\"user\""))
}

@Test func refusalCarriesTheServersMessageAndTask() throws {
    let body = """
    {"error":"cannot approve a running task","status":"running","permitted":["complete","cancel"],
     "task":{"id":7,"app":"claudio","title":"t","prompt":"p","status":"running","display_status":"running",
             "needs_approval":false,"holdable":false,"actions":[{"trigger":"complete","style":"default"}],
             "created_at":"2026-12-22T12:00:00Z"}}
    """
    let refusal = try #require(TransitionRefusal.decode(Data(body.utf8)))
    #expect(refusal.error == "cannot approve a running task")
    #expect(refusal.permitted == ["complete", "cancel"])
    #expect(refusal.task?.id == 7)
    #expect(refusal.task?.actions.map(\.trigger) == ["complete"])
}

@Test func refusalIsNilForABodyThatIsNotOne() {
    #expect(TransitionRefusal.decode(Data("not json".utf8)) == nil)
    #expect(TransitionRefusal.decode(Data("{}".utf8)) == nil)
}
