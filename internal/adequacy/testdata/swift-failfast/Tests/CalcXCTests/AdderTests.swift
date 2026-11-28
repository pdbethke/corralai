import Calc
import Foundation
import XCTest

// FF_XC_WANT makes testA fail; FF_XC_SLEEP is how long the test after it runs.
final class AdderTests: XCTestCase {
    func testA() {
        XCTAssertEqual(add(1, 1), Int(ProcessInfo.processInfo.environment["FF_XC_WANT"] ?? "2")!)
    }

    func testB() {
        Thread.sleep(forTimeInterval: Double(ProcessInfo.processInfo.environment["FF_XC_SLEEP"] ?? "0")!)
    }
}
