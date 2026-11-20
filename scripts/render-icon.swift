import AppKit
// usage: render input.svg output.png size [inset]
let a = CommandLine.arguments
guard let svg = NSImage(contentsOfFile: a[1]) else { fatalError("can't read svg") }
let size = Int(a[3])!, inset = a.count > 4 ? Double(a[4])! : 0
let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: size, pixelsHigh: size, bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
NSGraphicsContext.saveGraphicsState(); NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
let s = Double(size), m = s * inset
if inset > 0 { let sh = NSShadow(); sh.shadowColor = NSColor.black.withAlphaComponent(0.3); sh.shadowBlurRadius = s * 0.022; sh.shadowOffset = NSSize(width: 0, height: -s * 0.012); sh.set() }
svg.draw(in: NSRect(x: m, y: m + (inset > 0 ? s * 0.008 : 0), width: s - 2*m, height: s - 2*m))
NSGraphicsContext.restoreGraphicsState()
try! rep.representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: a[2]))
