# Async Document Review — Phase P6 (iOS `WKWebView` & deep link) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The iPhone app lists async document reviews in the Inbox, opens a review in a `WKWebView` of `/r/{id}?client=ios`, and opens it straight from a `review_id` push.

**Architecture:** Wire types, URL builders and push routing go in `ClaudioCore` (plain Foundation, unit-tested on Linux with `CLAUDIO_CORE_ONLY=1 swift test`). The SwiftUI target gets a thin `ReviewWebView`, `InboxStore` review state fed by `GET /api/reviews` plus the `review.*` WebSocket events, and review rows in the existing Next / Answered segments. All review UI (selection, comments, decisions) stays in the server-rendered web page (P2); the app only hosts it and reacts to its `decided` message.

**Tech Stack:** Swift 6, SwiftUI, WebKit, Swift Testing (`import Testing`), `ios/Package.swift`.

**Owned by other plans (do not build here):** store/model (P1), render and web page (P2), HTTP routes, WS events and APNs (P3), MCP/CLI (P4), decision→task wiring (P5), agents-configs cutover (P7). This plan consumes their wire contract from spec §7.2, §8, §10.2, §11.

**Wire contract relied on (spec §7.2/§8/§11):**
- `GET /api/reviews?status=open|revising|decided&app=&limit=` → `[Review]` without `content`/`blocks`; `DELETE /api/reviews/{id}` (409 while `open`/`revising`).
- WS `model.Event` gains `review` (a `Review`) and `review_annotation`; event types `review.created`, `review.updated`, `review.deleted`, `review.annotation.*`.
- Push userInfo carries `review_id` (number), `version`, `event` (`review_created` | `review_revised`).
- Web page posts `window.webkit.messageHandlers.claudio.postMessage({type: "decided", ...})` when `?client=ios`.
- Before Task 2, run `grep -n 'json:"review' internal/model/model.go` in the repo root. If P3 has landed and the `Event` tags differ from `review` / `review_annotation`, use the real keys in `ServerEvent` (the decoder converts snake_case to camelCase automatically).

## File Structure

| File | Responsibility |
|---|---|
| Create `ios/Sources/ClaudioCore/Review.swift` | `ReviewStatus`, `ReviewDecision`, `Review`, `ReviewAnnotation`, `ReviewGrouping` (list rules) |
| Modify `ios/Sources/ClaudioCore/Models.swift` | `ServerEvent.review`, `.reviewAnnotation` |
| Modify `ios/Sources/ClaudioCore/APIRoutes.swift` | `reviews`, `review`, `reviewPage` |
| Modify `ios/Sources/ClaudioCore/PushPayload.swift` | `reviewID(from:)`, `PushTarget.review`, `PushRoute.review` |
| Modify `ios/Sources/ClaudioCore/InboxGrouping.swift` | `InboxRoute.review`, `AppTab.tab(for:)` |
| Create `ios/Tests/ClaudioCoreTests/ReviewModelTests.swift` | decoding, grouping, event tests |
| Modify `ios/Tests/ClaudioCoreTests/PushPayloadTests.swift` | review push routing |
| Create `ios/Tests/ClaudioCoreTests/ReviewRoutesTests.swift` | URL tests |
| Modify `ios/Sources/Claudio/APIClient.swift` | `reviews(status:)`, `deleteReview` |
| Create `ios/Sources/Claudio/ReviewWebView.swift` | `ReviewWebView` (UIViewRepresentable), `ReviewScreen` (SwiftUI page with title) |
| Modify `ios/Sources/Claudio/InboxStore.swift` | `reviews` state, refresh, event apply, delete |
| Modify `ios/Sources/Claudio/InboxView.swift` | review rows, destination, push deep link |
| Modify `ios/README.md` | one line on review screen |

Run all tests from `ios/` with `CLAUDIO_CORE_ONLY=1 swift test`. The SwiftUI target does not build on Linux; verify it with `./build.sh` on the PC (see `ios/README.md`). Do NOT run `./deploy` from this plan; the repo's deploy-ios rule applies after the last task of the whole feature.

---

### Task 1: Review wire models

**Files:**
- Create: `ios/Sources/ClaudioCore/Review.swift`
- Test: `ios/Tests/ClaudioCoreTests/ReviewModelTests.swift`

- [ ] **Step 1: Write the failing test**

```swift
import Foundation
import Testing
import ClaudioCore

@Suite struct ReviewModelTests {
    static let listJSON = """
    {"id":42,"root_review_id":40,"previous_review_id":41,"version":2,"app":"claudio",
     "path":"docs/spec.md","title":"Async review","summary":"Design spec","change_summary":"Cut scope",
     "diff_summary":"+12 -3","attention":"silent","status":"open","annotation_count":3,
     "url":"http://h/r/42","created_at":"2026-12-22T12:00:00.123456789Z","machine":"pc"}
    """

    @Test func decodesAReviewListItem() throws {
        let r = try JSON.decoder.decode(Review.self, from: Data(Self.listJSON.utf8))
        #expect(r.id == 42)
        #expect(r.version == 2)
        #expect(r.previousReviewId == 41)
        #expect(r.status == .open)
        #expect(r.decision == nil)
        #expect(r.annotationCount == 3)
        #expect(r.changeSummary == "Cut scope")
        #expect(r.label == "claudio · pc")
    }

    @Test func decodesADecidedReviewWithAnnotations() throws {
        let json = """
        {"id":7,"version":1,"app":"claudio","title":"T","summary":"","attention":"silent","status":"decided",
         "decision":"changes_requested","note":"see inline","decided_source":"ios","annotation_count":1,
         "url":"u","created_at":"2026-12-22T12:00:00Z","decided_at":"2026-12-22T13:00:00Z","revision_task_id":9,
         "annotations":[{"id":1,"review_id":7,"kind":"comment","start_block":"b1","end_block":"b1",
           "start_offset":0,"end_offset":4,"quote":"word","line_start":3,"line_end":3,"body":"why?",
           "source":"ios","created_at":"2026-12-22T12:30:00Z","updated_at":"2026-12-22T12:30:00Z"}]}
        """
        let r = try JSON.decoder.decode(Review.self, from: Data(json.utf8))
        #expect(r.decision == .changesRequested)
        #expect(r.revisionTaskId == 9)
        #expect(r.decidedAt != nil)
        #expect(r.annotations?.first?.kind == "comment")
        #expect(r.annotations?.first?.quote == "word")
        #expect(r.label == "claudio")
    }

    @Test func unknownStatusAndDecisionDoNotBreakDecoding() throws {
        let json = Self.listJSON
            .replacingOccurrences(of: "\"open\"", with: "\"archived\"")
        let r = try JSON.decoder.decode(Review.self, from: Data(json.utf8))
        #expect(r.status == .unknown)
        #expect(ReviewDecision(rawValue: "approved_with_note") == .approvedWithNote)
    }
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter ReviewModelTests`
Expected: FAIL to compile, "cannot find 'Review' in scope".

- [ ] **Step 3: Write minimal implementation** — `ios/Sources/ClaudioCore/Review.swift`

```swift
import Foundation

/// Lifecycle of a review (internal/model: ReviewStatus*). Anything a newer server adds
/// decodes as .unknown so one new value never fails a whole list.
public enum ReviewStatus: String, Codable, Hashable, Sendable {
    case draft, open, decided, revising, superseded, unknown

    public init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self = ReviewStatus(rawValue: raw) ?? .unknown
    }
}

/// The four decisions (internal/model: ReviewDecision*).
public enum ReviewDecision: String, Codable, Hashable, Sendable {
    case approved
    case approvedWithNote = "approved_with_note"
    case changesRequested = "changes_requested"
    case rejected
    case unknown

    public init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self = ReviewDecision(rawValue: raw) ?? .unknown
    }

    /// Short label for the Answered rows.
    public var title: String {
        switch self {
        case .approved: "Approved"
        case .approvedWithNote: "Approved with note"
        case .changesRequested: "Feedback sent"
        case .rejected: "Rejected"
        case .unknown: "Decided"
        }
    }
}

/// A text-range comment or deletion (internal/model: ReviewAnnotation). The app only reads
/// these (the web page edits them), so `kind` and `source` stay plain strings.
public struct ReviewAnnotation: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var reviewId: Int64
    public var kind: String // "comment" | "deletion"
    public var startBlock: String
    public var endBlock: String
    public var startOffset: Int
    public var endOffset: Int
    public var quote: String
    public var prefix: String?
    public var suffix: String?
    public var lineStart: Int
    public var lineEnd: Int
    public var body: String?
    public var source: String
    public var createdAt: Date
    public var updatedAt: Date
}

/// A review as GET /api/reviews and the review.* events send it (internal/model: Review).
/// `content` and `blocks` are left out on purpose: the web view loads the page itself.
public struct Review: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var rootReviewId: Int64?
    public var previousReviewId: Int64?
    public var nextReviewId: Int64?
    public var version: Int
    public var sessionId: String?
    public var taskId: Int64?
    public var revisionTaskId: Int64?
    public var machine: String?
    public var cwd: String?
    public var app: String
    public var path: String?
    public var title: String
    public var summary: String
    public var changeSummary: String?
    public var diffSummary: String?
    public var attention: String
    public var status: ReviewStatus
    public var decision: ReviewDecision?
    public var note: String?
    public var decidedSource: String?
    public var annotationCount: Int
    public var url: String
    public var createdAt: Date
    public var decidedAt: Date?
    public var annotations: [ReviewAnnotation]?

    /// "claudio · pc", or just the app when the machine is unknown.
    public var label: String {
        guard let machine, !machine.isEmpty else { return app }
        return "\(app) · \(machine)"
    }
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter ReviewModelTests`
Expected: PASS (3 tests).

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/Review.swift ios/Tests/ClaudioCoreTests/ReviewModelTests.swift
git commit -m "ios: ClaudioCore Review and ReviewAnnotation wire models"
```

---

### Task 2: `ServerEvent` carries reviews, plus list grouping rules

**Files:**
- Modify: `ios/Sources/ClaudioCore/Models.swift` (`ServerEvent`)
- Modify: `ios/Sources/ClaudioCore/Review.swift` (append `ReviewGrouping`)
- Test: `ios/Tests/ClaudioCoreTests/ReviewModelTests.swift`

`ReviewGrouping` is the pure logic the store and Inbox use, so it is tested on Linux: which reviews are pending, which are answered, how an event changes a list.

- [ ] **Step 1: Write the failing tests** (append inside `ReviewModelTests`)

```swift
    private func review(_ id: Int64, _ status: ReviewStatus, at seconds: TimeInterval = 0) -> Review {
        var r = try! JSON.decoder.decode(Review.self, from: Data(Self.listJSON.utf8))
        r.id = id
        r.status = status
        r.createdAt = Date(timeIntervalSince1970: seconds)
        return r
    }

    @Test func serverEventDecodesAReview() throws {
        let json = "{\"type\":\"review.created\",\"review\":\(Self.listJSON)}"
        let e = try JSON.decoder.decode(ServerEvent.self, from: Data(json.utf8))
        #expect(e.type == "review.created")
        #expect(e.review?.id == 42)
        #expect(e.question == nil)
    }

    @Test func pendingHoldsOpenAndRevisingNewestFirst() {
        let all = [review(1, .open, at: 10), review(2, .decided, at: 20), review(3, .revising, at: 30),
                   review(4, .superseded, at: 40), review(5, .draft, at: 50)]
        #expect(ReviewGrouping.pending(all).map(\.id) == [3, 1])
        #expect(ReviewGrouping.answered(all).map(\.id) == [4, 2])
    }

    @Test func applyReplacesInsertsAndDeletes() {
        var list = [review(1, .open), review(2, .open)]
        list = ReviewGrouping.apply(review(1, .decided), deleted: false, to: list)
        #expect(list.first { $0.id == 1 }?.status == .decided)
        list = ReviewGrouping.apply(review(3, .open), deleted: false, to: list)
        #expect(list.count == 3)
        list = ReviewGrouping.apply(review(2, .open), deleted: true, to: list)
        #expect(list.map(\.id).sorted() == [1, 3])
    }

    @Test func eventTypeDecidesDeletion() {
        #expect(ReviewGrouping.isDeletion(ServerEvent(type: "review.deleted")))
        #expect(!ReviewGrouping.isDeletion(ServerEvent(type: "review.updated")))
    }

    @Test func canDeleteOnlyDecidedAndSuperseded() {
        #expect(ReviewGrouping.canDelete(review(1, .decided)))
        #expect(ReviewGrouping.canDelete(review(1, .superseded)))
        #expect(!ReviewGrouping.canDelete(review(1, .open)))
        #expect(!ReviewGrouping.canDelete(review(1, .revising)))
    }
```

- [ ] **Step 2: Run to verify failure**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter ReviewModelTests`
Expected: FAIL to compile (`ServerEvent` has no `review`, `ReviewGrouping` missing).

- [ ] **Step 3: Implement**

In `Models.swift`, replace `ServerEvent` with:

```swift
public struct ServerEvent: Codable, Sendable {
    public var type: String
    public var question: Question?
    public var task: ClaudioTask?
    public var dependency: TaskDependency?
    /// Set on orchestrate.queued and orchestrate.updated.
    public var orchestrateJob: OrchestrateJob?
    /// Set on review.created, review.updated and review.deleted.
    public var review: Review?
    /// Set on review.annotation.*. The app ignores these: the web page owns annotations.
    public var reviewAnnotation: ReviewAnnotation?

    public init(
        type: String,
        question: Question? = nil,
        task: ClaudioTask? = nil,
        dependency: TaskDependency? = nil,
        orchestrateJob: OrchestrateJob? = nil,
        review: Review? = nil,
        reviewAnnotation: ReviewAnnotation? = nil
    ) {
        self.type = type
        self.question = question
        self.task = task
        self.dependency = dependency
        self.orchestrateJob = orchestrateJob
        self.review = review
        self.reviewAnnotation = reviewAnnotation
    }
}
```

Append to `Review.swift`:

```swift
/// The Inbox's rules for reviews, kept here so the Linux test run checks them.
public enum ReviewGrouping {
    /// Next segment: reviews waiting on the user (open) or on an agent (revising), newest first.
    public static func pending(_ reviews: [Review]) -> [Review] {
        reviews.filter { $0.status == .open || $0.status == .revising }.newestFirst()
    }

    /// Answered segment: decided and superseded reviews, newest first.
    public static func answered(_ reviews: [Review]) -> [Review] {
        reviews.filter { $0.status == .decided || $0.status == .superseded }.newestFirst()
    }

    public static func isDeletion(_ event: ServerEvent) -> Bool { event.type == "review.deleted" }

    /// The server answers 409 for open and revising reviews.
    public static func canDelete(_ review: Review) -> Bool {
        review.status == .decided || review.status == .superseded
    }

    /// The list after one review.* event: replace by id, insert when new, drop when deleted.
    public static func apply(_ review: Review, deleted: Bool, to list: [Review]) -> [Review] {
        var next = list.filter { $0.id != review.id }
        if !deleted { next.append(review) }
        return next
    }
}

private extension Array where Element == Review {
    func newestFirst() -> [Review] {
        sorted { $0.createdAt != $1.createdAt ? $0.createdAt > $1.createdAt : $0.id > $1.id }
    }
}
```

- [ ] **Step 4: Run to verify pass**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test`
Expected: PASS, whole suite (existing `ServerEvent(...)` callers still compile: new params default to nil).

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/Models.swift ios/Sources/ClaudioCore/Review.swift ios/Tests/ClaudioCoreTests/ReviewModelTests.swift
git commit -m "ios: ServerEvent carries reviews; ReviewGrouping list rules"
```

---

### Task 3: Review routes in `APIRoutes`

**Files:**
- Modify: `ios/Sources/ClaudioCore/APIRoutes.swift`
- Create: `ios/Tests/ClaudioCoreTests/ReviewRoutesTests.swift`

- [ ] **Step 1: Write the failing test**

```swift
import Foundation
import Testing
import ClaudioCore

@Suite struct ReviewRoutesTests {
    let base = URL(string: "http://192.168.1.1:4610")!

    @Test func listRouteWithAndWithoutFilters() {
        #expect(APIRoutes.reviews(base).absoluteString == "http://192.168.1.1:4610/api/reviews")
        let url = APIRoutes.reviews(base, status: "open", limit: 50)
        let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems ?? []
        #expect(items.contains(URLQueryItem(name: "status", value: "open")))
        #expect(items.contains(URLQueryItem(name: "limit", value: "50")))
    }

    @Test func oneReviewRoute() {
        #expect(APIRoutes.review(base, id: 42).absoluteString == "http://192.168.1.1:4610/api/reviews/42")
    }

    @Test func reviewPageIsTheIOSClientView() {
        #expect(APIRoutes.reviewPage(base, id: 42).absoluteString == "http://192.168.1.1:4610/r/42?client=ios")
    }

    @Test func pageKeepsAServerPathPrefix() {
        let prefixed = URL(string: "https://host.example/claudio")!
        #expect(APIRoutes.reviewPage(prefixed, id: 7).absoluteString == "https://host.example/claudio/r/7?client=ios")
    }
}
```

- [ ] **Step 2: Run to verify failure**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter ReviewRoutesTests`
Expected: FAIL to compile, no `APIRoutes.reviews`.

- [ ] **Step 3: Implement** (add inside `enum APIRoutes`)

```swift
    /// GET: [Review] newest first, without content or blocks. `status` is open, revising or
    /// decided; nil lists every status.
    public static func reviews(_ base: URL, status: String? = nil, limit: Int? = nil) -> URL {
        let url = base.appending(path: "api/reviews")
        var items: [URLQueryItem] = []
        if let status { items.append(URLQueryItem(name: "status", value: status)) }
        if let limit { items.append(URLQueryItem(name: "limit", value: String(limit))) }
        guard !items.isEmpty, var components = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return url }
        components.queryItems = items
        return components.url ?? url
    }

    /// GET: one Review with content, blocks and annotations. DELETE: remove a decided or
    /// superseded review (409 while open or revising).
    public static func review(_ base: URL, id: Int64) -> URL {
        base.appending(path: "api/reviews").appending(component: String(id))
    }

    /// The embedded review page the app's web view loads; ?client=ios hides the page's own
    /// back/index chrome and makes it send "decided" to the app.
    public static func reviewPage(_ base: URL, id: Int64) -> URL {
        let url = base.appending(path: "r").appending(component: String(id))
        var components = URLComponents(url: url, resolvingAgainstBaseURL: false)!
        components.queryItems = [URLQueryItem(name: "client", value: "ios")]
        return components.url!
    }
```

- [ ] **Step 4: Run to verify pass**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter ReviewRoutesTests`
Expected: PASS (4 tests).

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/APIRoutes.swift ios/Tests/ClaudioCoreTests/ReviewRoutesTests.swift
git commit -m "ios: APIRoutes for reviews and the /r/{id}?client=ios page"
```

---

### Task 4: `PushRoute.review` and the deep-link rules

**Files:**
- Modify: `ios/Sources/ClaudioCore/PushPayload.swift`
- Modify: `ios/Sources/ClaudioCore/InboxGrouping.swift` (`InboxRoute`, `AppTab.tab(for:)`)
- Test: `ios/Tests/ClaudioCoreTests/PushPayloadTests.swift`

- [ ] **Step 1: Write the failing tests** (append inside `PushPayloadTests`)

```swift
    @Test func parsesReviewIDFromEveryNumberShape() {
        #expect(PushPayload.reviewID(from: ["review_id": 42]) == 42)
        #expect(PushPayload.reviewID(from: ["review_id": Int64(9)]) == 9)
        #expect(PushPayload.reviewID(from: ["review_id": NSNumber(value: 5)]) == 5)
        #expect(PushPayload.reviewID(from: ["review_id": "12"]) == 12)
        #expect(PushPayload.reviewID(from: [:]) == nil)
        #expect(PushPayload.reviewID(from: ["review_id": "nope"]) == nil)
    }

    @Test func reviewPushRoutesToTheReview() {
        let created: [AnyHashable: Any] = ["review_id": 42, "version": 1, "event": "review_created"]
        let revised: [AnyHashable: Any] = ["review_id": 43, "version": 2, "event": "review_revised"]
        #expect(PushPayload.route(from: created) == .review(42))
        #expect(PushPayload.route(from: revised) == .review(43))
        #expect(PushPayload.target(from: created) == .review(42))
    }

    @Test func reviewWinsOverQuestionAndTaskKeys() {
        let info: [AnyHashable: Any] = ["review_id": 42, "question_id": 1, "task_id": 2]
        #expect(PushPayload.route(from: info) == .review(42))
    }

    @Test func existingRoutesAreUnchanged() {
        #expect(PushPayload.route(from: ["question_id": 42]) == .question(42))
        #expect(PushPayload.route(from: ["task_id": 15]) == .taskDetail(15))
        #expect(PushPayload.route(from: ["aps": ["badge": 3]]) == nil)
    }

    @Test func reviewPushesOpenInTheInbox() {
        #expect(AppTab.tab(for: .review(42)) == .inbox)
        #expect(InboxRoute.review(42) == InboxRoute.review(42))
    }
```

- [ ] **Step 2: Run to verify failure**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter PushPayloadTests`
Expected: FAIL to compile (`reviewID`, `.review` missing).

- [ ] **Step 3: Implement**

`PushPayload.swift`:

```swift
public enum PushTarget: Hashable, Sendable {
    case question(Int64)
    case task(Int64)
    case project(Int64)
    case review(Int64)
}

public enum PushRoute: Hashable, Sendable {
    case question(Int64)
    case taskDetail(Int64)
    case review(Int64)
}
```

Add to `enum PushPayload`:

```swift
    public static func reviewID(from userInfo: [AnyHashable: Any]) -> Int64? {
        int64(userInfo["review_id"])
    }
```

In `target(from:)` insert as the first statement:

```swift
        if let id = reviewID(from: userInfo) {
            return .review(id)
        }
```

In `route(from:)` insert as the first statement:

```swift
        if let id = reviewID(from: userInfo) {
            return .review(id)
        }
```

Update the doc comment of `route(from:)` to say "reviews open their review page".

`InboxGrouping.swift`: add to `InboxRoute` `case review(Int64)` with doc `/// A review, opened in the web view from a Next or Answered row or a push.` and in `AppTab.tab(for:)` add `case .review: .inbox`.

- [ ] **Step 4: Run to verify pass**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test`
Expected: PASS, whole suite. (Core has no other exhaustive switches over `PushRoute`; the app target's switch is fixed in Task 8.)

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore ios/Tests/ClaudioCoreTests/PushPayloadTests.swift
git commit -m "ios: PushRoute.review and PushTarget.review from review_id pushes"
```

---

### Task 5: `APIClient` review calls

**Files:**
- Modify: `ios/Sources/Claudio/APIClient.swift`

SwiftUI-target code: not testable on Linux. Verify by `./build.sh` on the PC (xtool) at the end of Task 8.

- [ ] **Step 1: Add the calls** (inside `struct APIClient`, near `tasks()`)

```swift
    /// Reviews of one status (open, revising or decided), newest first; nil lists them all.
    /// A server from before async reviews answers 404: that is just "no reviews".
    func reviews(status: String? = nil) async throws -> [Review] {
        let (data, response) = try await URLSession.shared.data(from: APIRoutes.reviews(baseURL, status: status))
        if (response as? HTTPURLResponse)?.statusCode == 404 { return [] }
        try check(response, data)
        return try JSON.decoder.decode([Review].self, from: data)
    }

    /// Removes a decided or superseded review from history (409 while open or revising).
    func deleteReview(_ id: Int64) async throws {
        var req = URLRequest(url: APIRoutes.review(baseURL, id: id))
        req.httpMethod = "DELETE"
        let (data, response) = try await URLSession.shared.data(for: req)
        try check(response, data)
    }
```

- [ ] **Step 2: Commit**

```bash
git add ios/Sources/Claudio/APIClient.swift
git commit -m "ios: APIClient reviews and deleteReview"
```

---

### Task 6: `ReviewWebView` and `ReviewScreen`

**Files:**
- Create: `ios/Sources/Claudio/ReviewWebView.swift`

Behavior: loads `APIRoutes.reviewPage(serverURL, id)`; registers a `claudio` `WKScriptMessageHandler`; a `decided` message calls back so the store refreshes (and the screen can pop); links leaving the server origin open in Safari; `window.open`/`target=_blank` also go to Safari. Remove the handler on dismantle (the controller retains its handlers, which would leak the coordinator).

- [ ] **Step 1: Write the file**

```swift
#if canImport(UIKit)
import ClaudioCore
import SwiftUI
import UIKit
import WebKit

/// The review page (/r/{id}?client=ios) in a WKWebView. All review UI lives in that page;
/// this view only hosts it, forwards its "claudio" messages and sends other links to Safari.
struct ReviewWebView: UIViewRepresentable {
    var reviewID: Int64
    var serverURL: URL
    /// The page posted {type: "decided"}: the review changed state.
    var onDecided: () -> Void = {}

    func makeCoordinator() -> Coordinator { Coordinator(serverURL: serverURL, onDecided: onDecided) }

    func makeUIView(context: Context) -> WKWebView {
        let config = WKWebViewConfiguration()
        config.userContentController.add(context.coordinator, name: Coordinator.handlerName)
        let view = WKWebView(frame: .zero, configuration: config)
        view.navigationDelegate = context.coordinator
        view.uiDelegate = context.coordinator
        view.allowsBackForwardNavigationGestures = false
        view.load(URLRequest(url: APIRoutes.reviewPage(serverURL, id: reviewID)))
        return view
    }

    func updateUIView(_ view: WKWebView, context: Context) {
        context.coordinator.serverURL = serverURL
        context.coordinator.onDecided = onDecided
    }

    static func dismantleUIView(_ view: WKWebView, coordinator: Coordinator) {
        view.configuration.userContentController.removeScriptMessageHandler(forName: Coordinator.handlerName)
    }

    @MainActor
    final class Coordinator: NSObject, WKScriptMessageHandler, WKNavigationDelegate, WKUIDelegate {
        static let handlerName = "claudio"
        var serverURL: URL
        var onDecided: () -> Void

        init(serverURL: URL, onDecided: @escaping () -> Void) {
            self.serverURL = serverURL
            self.onDecided = onDecided
        }

        func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
            guard let body = message.body as? [String: Any], body["type"] as? String == "decided" else { return }
            onDecided()
        }

        func webView(
            _ webView: WKWebView,
            decidePolicyFor action: WKNavigationAction,
            decisionHandler: @escaping (WKNavigationActionPolicy) -> Void
        ) {
            guard let url = action.request.url, action.navigationType == .linkActivated else {
                decisionHandler(.allow)
                return
            }
            if url.host() == serverURL.host(), url.port == serverURL.port {
                decisionHandler(.allow)
            } else {
                UIApplication.shared.open(url)
                decisionHandler(.cancel)
            }
        }

        /// target="_blank" and window.open: never a second web view, always Safari.
        func webView(
            _ webView: WKWebView,
            createWebViewWith configuration: WKWebViewConfiguration,
            for action: WKNavigationAction,
            windowFeatures: WKWindowFeatures
        ) -> WKWebView? {
            if let url = action.request.url { UIApplication.shared.open(url) }
            return nil
        }
    }
}

/// A pushed review screen: the web view under a title taken from the store when known.
struct ReviewScreen: View {
    @Environment(InboxStore.self) private var store
    var reviewID: Int64

    var body: some View {
        ReviewWebView(reviewID: reviewID, serverURL: store.serverURL) {
            Task { try? await store.refresh() }
        }
        .ignoresSafeArea(edges: .bottom)
        .navigationTitle(store.review(id: reviewID)?.title ?? "Review")
        .navigationBarTitleDisplayMode(.inline)
    }
}
#endif
```

- [ ] **Step 2: Commit**

```bash
git add ios/Sources/Claudio/ReviewWebView.swift
git commit -m "ios: ReviewWebView hosting /r/{id}?client=ios with claudio message handler"
```

---

### Task 7: `InboxStore` review state

**Files:**
- Modify: `ios/Sources/Claudio/InboxStore.swift`

- [ ] **Step 1: State and accessors.** After `var answered: [Question] = []` add:

```swift
    /// Every review the server lists (open, revising, decided, superseded), kept in sync by review.* events.
    var reviews: [Review] = []
```

and below `inboxSections`:

```swift
    /// Reviews waiting on the user or on a revising agent, newest first.
    var pendingReviews: [Review] { ReviewGrouping.pending(reviews) }
    /// Decided and superseded reviews, newest first.
    var answeredReviews: [Review] { ReviewGrouping.answered(reviews) }

    func review(id: Int64) -> Review? { reviews.first { $0.id == id } }
```

- [ ] **Step 2: Fetch in `refresh()`.** Next to the `fetchedTasks` line add `async let fetchedReviews: [Review]? = try? client.reviews()` (optional: a failed or old-server fetch never costs the questions). After the `if let taskList = await fetchedTasks { ... }` block add:

```swift
        if let reviewList = await fetchedReviews {
            reviews = reviewList
        }
```

- [ ] **Step 3: Apply events.** At the top of `apply(_ event: ServerEvent)` add:

```swift
        if let r = event.review {
            reviews = ReviewGrouping.apply(r, deleted: ReviewGrouping.isDeletion(event), to: reviews)
        }
```

(`review.annotation.*` events are ignored on purpose; the list reads `annotationCount` from the next `review.updated`/refetch, and the page itself is live.)

- [ ] **Step 4: Delete.** Add next to `deleteQuestion`:

```swift
    func deleteReview(_ r: Review) async throws {
        guard ReviewGrouping.canDelete(r) else { return }
        try await client.deleteReview(r.id)
        reviews = ReviewGrouping.apply(r, deleted: true, to: reviews)
    }
```

- [ ] **Step 5: Badge.** Spec §11 pushes a badge from the server's open count, and `syncBadge(open.count)` would overwrite it. Change both `PushManager.shared.syncBadge(open.count)` call sites in `refresh()` (and any other `syncBadge(` call: `grep -n syncBadge ios/Sources`) to `PushManager.shared.syncBadge(open.count + ReviewGrouping.pending(reviews).filter { $0.status == .open }.count)`, and change the Inbox tab `.badge(store.open.count)` in Task 8 the same way.

- [ ] **Step 6: Commit**

```bash
git add ios/Sources/Claudio/InboxStore.swift
git commit -m "ios: InboxStore keeps reviews in sync from /api/reviews and review.* events"
```

---

### Task 8: Inbox rows and the push deep link

**Files:**
- Modify: `ios/Sources/Claudio/InboxView.swift`

- [ ] **Step 1: Rows.** Add after `QuestionRow`:

```swift
/// One review in the Next or Answered segment: document icon, title, app, version, annotations.
/// A revising review shows a spinner (an agent is on it); a decided one shows its decision.
struct ReviewRow: View {
    var review: Review

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: "doc.text").foregroundStyle(.secondary)
            VStack(alignment: .leading, spacing: 4) {
                Text(review.title).lineLimit(2)
                HStack(spacing: 6) {
                    Text(review.label)
                    Text("v\(review.version)")
                    if review.annotationCount > 0 {
                        Label("\(review.annotationCount)", systemImage: "text.bubble")
                    }
                }
                .font(.caption).foregroundStyle(.secondary)
                if review.status == .revising {
                    HStack(spacing: 6) {
                        ProgressView().controlSize(.mini)
                        Text(review.revisionTaskId.map { "Revising · task #\($0)" } ?? "Revising")
                    }
                    .font(.caption).foregroundStyle(.secondary)
                } else if review.status == .superseded {
                    Text("Superseded").font(.caption).foregroundStyle(.secondary)
                } else if let decision = review.decision {
                    Text(decision.title).font(.caption).foregroundStyle(.secondary)
                }
            }
        }
    }
}
```

- [ ] **Step 2: Next segment.** `OpenInboxList` takes `sections: InboxSections`; add `@Environment(InboxStore.self) private var store` already exists. At the top of its `List { ... }` add:

```swift
            if !store.pendingReviews.isEmpty {
                Section("Reviews") {
                    ForEach(store.pendingReviews) { review in
                        NavigationLink(value: InboxRoute.review(review.id)) { ReviewRow(review: review) }
                    }
                }
            }
```

and make the empty overlay `if sections.isEmpty && store.pendingReviews.isEmpty`.

- [ ] **Step 3: Answered segment.** Replace `QuestionList(questions: store.answered, empty: "Nothing answered yet")` in `InboxSegmentsView` with `AnsweredInboxList()` and add:

```swift
/// The Answered segment: decided and superseded reviews above answered questions.
struct AnsweredInboxList: View {
    @Environment(InboxStore.self) private var store

    var body: some View {
        List {
            if !store.answeredReviews.isEmpty {
                Section("Reviews") {
                    ForEach(store.answeredReviews) { review in
                        NavigationLink(value: InboxRoute.review(review.id)) { ReviewRow(review: review) }
                            .swipeActions {
                                Button(role: .destructive) {
                                    Task { try? await store.deleteReview(review) }
                                } label: { Label("Delete", systemImage: "trash") }
                            }
                    }
                }
            }
            Section(store.answeredReviews.isEmpty ? "" : "Questions") {
                ForEach(store.answered) { q in
                    NavigationLink(value: InboxRoute.question(q)) { QuestionRow(question: q) }
                }
            }
        }
        .overlay {
            if store.answered.isEmpty && store.answeredReviews.isEmpty {
                ContentUnavailableView("Nothing answered yet", systemImage: "tray")
            }
        }
    }
}
```

(`QuestionList` stays: other callers keep using it. If `grep -n 'QuestionList(' ios/Sources` shows none left, delete the struct.)

- [ ] **Step 4: Destination.** In `InboxSegmentsView`'s `navigationDestination(for: InboxRoute.self)` switch add:

```swift
            case .review(let id):
                #if canImport(UIKit)
                ReviewScreen(reviewID: id)
                #endif
```

- [ ] **Step 5: Badge.** Change `.badge(store.open.count)` to `.badge(store.open.count + store.pendingReviews.filter { $0.status == .open }.count)`.

- [ ] **Step 6: Push deep link.** In `openPendingPush()` add a case before `.taskDetail`:

```swift
        case .review(let id):
            if store.review(id: id) == nil {
                try? await store.refresh()
            }
            guard !Task.isCancelled else { return }
            selectedTab = tab
            if let review = store.review(id: id) {
                inboxSegment = review.status == .open || review.status == .revising ? .next : .answered
            }
            // Open the page even when the list is missing it: the page loads by id.
            openPath = [.review(id)]
```

- [ ] **Step 7: Build and run the Linux suite**

Run: `cd ios && CLAUDIO_CORE_ONLY=1 swift test` → Expected: PASS.
Run: `cd ios && ./build.sh` on the PC (or `ssh pc` per the my-machines rule; this needs `xtool`) → Expected: `xtool/Claudio.app` written with no Swift errors. If the PC is down, say so in the task summary instead of claiming the app target compiled.

- [ ] **Step 8: Commit**

```bash
git add ios/Sources/Claudio/InboxView.swift
git commit -m "ios: Inbox review rows, ReviewScreen destination and review push deep link"
```

---

### Task 9: Docs and final check

**Files:**
- Modify: `ios/README.md`

- [ ] **Step 1:** Under the `Sources/ClaudioCore` bullet list add: "`Review.swift`: async document review wire models and the Inbox rules; the review screen itself is the server's `/r/{id}` page in `ReviewWebView`."
- [ ] **Step 2:** Run `cd ios && CLAUDIO_CORE_ONLY=1 swift test` → Expected: PASS, all suites.
- [ ] **Step 3: Manual e2e (needs P1–P5 deployed; record the result, do not fake it):** create a review with `claudio review`, confirm a row in Inbox → Next; tap the push and confirm `ReviewScreen` opens straight on the page; select a word, comment, tap Approve and confirm the row moves to Answered without a manual refresh; swipe-delete it.
- [ ] **Step 4: Commit**

```bash
git add ios/README.md
git commit -m "ios: document the review screen in the README"
```

## Self-Review

- **Spec coverage (§10.2, §11, §14 iOS, P6):** `Review`/`ReviewAnnotation`/enums → T1; `ServerEvent` + `review.*` → T2, T7; `APIRoutes` incl. `/r/{id}?client=ios` → T3; `reviewID(from:)`, `PushTarget.review`, `PushRoute.review`, `route(from:)` checks review first → T4; `ReviewWebView` with `claudio` handler and Safari for external links → T6; Inbox Pending (open + revising spinner/task badge, title, app, version, count) and Answered (decided) and `pendingRoute` `.review(id)` push → T8; ClaudioCore unit tests for decoding, routes, `route(from:)` → T1–T4.
- **Deliberate deviations:** the spec's `Claudio/ReviewWebView.swift` also holds `ReviewScreen`; decision POST is not in the app (decisions happen in the page, YAGNI); the Answered tab also lists superseded reviews so a v1 replaced by v2 stays reachable; `Review` omits `content`/`blocks` (web view loads them).
- **Placeholders:** none; the one conditional (Event JSON tag check) is an explicit grep in the contract section.
- **Type consistency:** `Review`, `ReviewStatus`, `ReviewDecision`, `ReviewGrouping.{pending,answered,apply,isDeletion,canDelete}`, `APIRoutes.{reviews,review,reviewPage}`, `InboxRoute.review(Int64)`, `PushRoute.review(Int64)`, `InboxStore.{reviews,pendingReviews,answeredReviews,review(id:),deleteReview}`, `APIClient.{reviews,deleteReview}`, `ReviewWebView`, `ReviewScreen`, `ReviewRow`, `AnsweredInboxList` are used with the same names in every task.
