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
