import Foundation
import Testing
import ClaudioCore

@Test func appRoutesLiveUnderApiApps() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.apps(base).absoluteString == "http://192.168.1.1:4610/api/apps")
    #expect(APIRoutes.appGraph(base, app: "claudio").absoluteString == "http://192.168.1.1:4610/api/apps/claudio/graph")
    #expect(APIRoutes.projects(base, app: "claudio").absoluteString == "http://192.168.1.1:4610/api/apps/claudio/projects")
}

@Test func appRoutesIgnoreATrailingSlashOnTheServerURL() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610/"))
    #expect(APIRoutes.appGraph(base, app: "claudio").absoluteString == "http://192.168.1.1:4610/api/apps/claudio/graph")
}

@Test func appRoutesEscapeTheAppName() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.appGraph(base, app: "my app").absoluteString == "http://192.168.1.1:4610/api/apps/my%20app/graph")
    #expect(APIRoutes.appGraph(base, app: "a/b").absoluteString == "http://192.168.1.1:4610/api/apps/a%2Fb/graph")
}

@Test func orchestrateQueueRoutes() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.orchestrateJobs(base).absoluteString == "http://192.168.1.1:4610/api/orchestrate/jobs")
    #expect(APIRoutes.retryOrchestrateJob(base, id: 42).absoluteString == "http://192.168.1.1:4610/api/orchestrate/jobs/42/retry")
}

@Test func approveProjectRoute() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.approveProject(base, id: 7).absoluteString == "http://192.168.1.1:4610/api/projects/7/approve")
}

@Test func taskOrderRouteAndBody() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.taskOrder(base).absoluteString == "http://192.168.1.1:4610/api/tasks/order")
    #expect(APIRoutes.placementOrder(base).absoluteString == "http://192.168.1.1:4610/api/tasks/placement-order")
    let body = try JSON.encoder.encode(TaskOrderRequest(taskIds: [3, 1]))
    #expect(String(decoding: body, as: UTF8.self) == #"{"task_ids":[3,1]}"#)
}

@Test func modelSettingsRoute() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.modelSettings(base).absoluteString == "http://192.168.1.1:4610/api/settings/models")
    #expect(APIRoutes.availableModels(base).absoluteString == "http://192.168.1.1:4610/api/settings/models/available")
}

@Test func agentSettingsRoute() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.agentSettings(base).absoluteString == "http://192.168.1.1:4610/api/settings/agents")
}

@Test func explainerSettingsRoute() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.explainerSettings(base).absoluteString == "http://192.168.1.1:4610/api/settings/explainer")
}

@Test func skillsRoute() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.skills(base).absoluteString == "http://192.168.1.1:4610/api/skills")
    #expect(APIRoutes.skills(base, app: nil).absoluteString == "http://192.168.1.1:4610/api/skills")
}

@Test func skillsRouteOfAnApp() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.skills(base, app: "ai-job-search").absoluteString == "http://192.168.1.1:4610/api/skills?app=ai-job-search")
    #expect(APIRoutes.skills(base, app: "a b&c+d").absoluteString == "http://192.168.1.1:4610/api/skills?app=a%20b%26c%2Bd")
}

@Test func allProjectsRoute() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.allProjects(base).absoluteString == "http://192.168.1.1:4610/api/projects")
    let trailing = try #require(URL(string: "http://192.168.1.1:4610/"))
    #expect(APIRoutes.allProjects(trailing).absoluteString == "http://192.168.1.1:4610/api/projects")
}
