//go:build !rp2040 && !rp2350

package runtime

// deferFrameIntact reports whether a panic may unwind to frame. Only the
// RP2040 and RP2350 linker scripts give the code's bounds to check the
// frame against, so every other target unwinds to every frame.
func deferFrameIntact(frame *deferFrame) bool {
	return true
}
