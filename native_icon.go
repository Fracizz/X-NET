package main

import (
	_ "embed"
	"encoding/binary"

	"github.com/egoist/mygo/ui"
)

// The multi-size icon is drawn from resources/icon.svg.
//
//go:embed resources/app.ico
var appIcons []byte

// iconFrame returns the PNG of the side×side frame of an ICO, or nil.
func iconFrame(ico []byte, side int) []byte {
	if len(ico) < 6 {
		return nil
	}
	for i, n := 0, int(binary.LittleEndian.Uint16(ico[4:])); i < n; i++ {
		off := 6 + 16*i
		if off+16 > len(ico) {
			return nil
		}
		frame := ico[off : off+16]
		// A width or height of 0 means 256 in an ICO directory.
		if frame[0] != byte(side) || frame[1] != byte(side) {
			continue
		}
		start := uint64(binary.LittleEndian.Uint32(frame[12:]))
		end := start + uint64(binary.LittleEndian.Uint32(frame[8:]))
		if end <= uint64(len(ico)) {
			return ico[start:end]
		}
	}
	return nil
}

var appLogo, _ = ui.DecodeBitmap(iconFrame(appIcons, 128))

func navIcon(path string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg width="24" height="24" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" d="` + path + `"/></svg>`))
}

var (
	iconPC       = navIcon("M6 3h12a2 2 0 0 1 2 2v9H4V5a2 2 0 0 1 2-2ZM12 14v4m-5 2h10")
	iconMesh     = navIcon("M12 2a3 3 0 1 1 0 6 3 3 0 1 1 0-6ZM5 16a3 3 0 1 1 0 6 3 3 0 1 1 0-6ZM19 16a3 3 0 1 1 0 6 3 3 0 1 1 0-6ZM10 8l-4 8m8-8 4 8M8 19h8")
	iconNetwork  = navIcon("M9 3h6v5H9zM3 16h6v5H3zM15 16h6v5h-6zM12 8v4M6 16v-4h12v4")
	iconTerminal = navIcon("M5 4h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2ZM7 9l3 3-3 3m6 0h4")
	iconHub      = navIcon("M5 3h14a2 2 0 0 1 2 2v5H3V5a2 2 0 0 1 2-2ZM3 14h18v5a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2ZM7 6.5h.1M7 17.5h.1M11 6.5h6M11 17.5h6")
	iconSettings = navIcon("M3 7h8M16 7h5M3 17h4M12 17h9M16 7a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0M12 17a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0")
	iconCheck    = navIcon("M5 12.5l4.5 4.5L19 7.5")
	iconWarn     = navIcon("M12 4l9 16H3ZM12 10v4.500M12 17.300h.1")
	iconWait     = navIcon("M12 3a9 9 0 1 1 0 18 9 9 0 1 1 0-18ZM12 7.500V12l3 2")
	iconCopy     = navIcon("M9 9h11v11H9zM5 15H4V4h11v1")
	iconMore     = navIcon("M5 11.5a.5.5 0 1 1 0 1 .5.5 0 1 1 0-1ZM12 11.5a.5.5 0 1 1 0 1 .5.5 0 1 1 0-1ZM19 11.5a.5.5 0 1 1 0 1 .5.5 0 1 1 0-1Z")
	iconRight    = navIcon("M9 6l6 6-6 6")
	iconDown     = navIcon("M6 9l6 6 6-6")
)
