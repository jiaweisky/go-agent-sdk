import AppKit
import Foundation
import Vision

struct Box: Codable {
    let text: String
    let x: Double
    let y: Double
    let width: Double
    let height: Double
    let confidence: Double
}

func fail(_ message: String, code: Int32) -> Never {
    FileHandle.standardError.write((message + "\n").data(using: .utf8)!)
    exit(code)
}

guard CommandLine.arguments.count >= 2 else {
    fail("usage: visionocr <image>", code: 2)
}

let path = CommandLine.arguments[1]
guard let image = NSImage(contentsOfFile: path),
      let cgImage = image.cgImage(forProposedRect: nil, context: nil, hints: nil) else {
    fail("visionocr: cannot read image", code: 3)
}

let width = Double(cgImage.width)
let height = Double(cgImage.height)

let request = VNRecognizeTextRequest()
request.recognitionLevel = .accurate
request.usesLanguageCorrection = true
request.recognitionLanguages = ["zh-Hans", "en-US"]

let handler = VNImageRequestHandler(cgImage: cgImage, options: [:])
do {
    try handler.perform([request])
} catch {
    fail("visionocr: \(error)", code: 4)
}

var boxes: [Box] = []
for observation in request.results ?? [] {
    guard let candidate = observation.topCandidates(1).first else { continue }

    let rect = observation.boundingBox
    let x = rect.minX * width
    let y = (1.0 - rect.maxY) * height
    let w = rect.width * width
    let h = rect.height * height

    boxes.append(Box(text: candidate.string, x: x, y: y, width: w, height: h,
                     confidence: Double(candidate.confidence)))
}

let encoder = JSONEncoder()
if let data = try? encoder.encode(boxes) {
    FileHandle.standardOutput.write(data)
    FileHandle.standardOutput.write("\n".data(using: .utf8)!)
}
