import Calc
import Foundation
import Testing

// FF_ST_WANT makes a() fail; FF_ST_SLEEP is how long the test after it runs.
@Suite(.serialized) struct Arith {
    @Test func a() {
        #expect(add(1, 1) == Int(ProcessInfo.processInfo.environment["FF_ST_WANT"] ?? "2")!)
    }

    @Test func b() async throws {
        try await Task.sleep(for: .seconds(Double(ProcessInfo.processInfo.environment["FF_ST_SLEEP"] ?? "0")!))
    }
}
