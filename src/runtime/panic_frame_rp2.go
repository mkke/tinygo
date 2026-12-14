//go:build rp2040 || rp2350

package runtime

import "unsafe"

//go:extern _text_start
var textStartSymbol [0]byte

//go:extern _text_end
var textEndSymbol [0]byte

// deferFrameIntact reports whether a panic may unwind to frame: its saved
// PC lies in the program's code and its saved SP above the current one,
// inside RAM. A frame on a stack that something overwrote fails this, and
// a longjmp through it would jump to whatever the overwritten words hold.
func deferFrameIntact(frame *deferFrame) bool {
	pc := uintptr(frame.JumpPC) &^ 1
	sp := uintptr(frame.JumpSP)
	return pc >= uintptr(unsafe.Pointer(&textStartSymbol)) && pc < uintptr(unsafe.Pointer(&textEndSymbol)) &&
		sp > getCurrentStackPointer() && sp <= uintptr(unsafe.Pointer(&heapEndSymbol))
}
