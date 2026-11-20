// pdftext prints the text of a PDF, one page after another, each preceded by
// a form feed and "[page N]". Ark uses it to let search and the assistant
// read inside documents. Usage: pdftext FILE [FIRST [LAST]]
import Foundation
import PDFKit

let args = CommandLine.arguments
guard args.count >= 2, let doc = PDFDocument(url: URL(fileURLWithPath: args[1])) else {
    FileHandle.standardError.write("pdftext: cannot open the document\n".data(using: .utf8)!)
    exit(1)
}
let first = max(1, args.count > 2 ? Int(args[2]) ?? 1 : 1)
let last = min(doc.pageCount, args.count > 3 ? Int(args[3]) ?? doc.pageCount : doc.pageCount)
let out = FileHandle.standardOutput
if first <= last {
    for n in first...last {
        autoreleasepool {
            let text = doc.page(at: n - 1)?.string ?? ""
            out.write("\u{0C}[page \(n)]\n\(text)\n".data(using: .utf8)!)
        }
    }
}
