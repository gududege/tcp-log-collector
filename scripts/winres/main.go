// Command winres generates Windows executable resources (application icon).
//
// The Go linker links *.syso files in the main package directory that match the target
// platform into the executable. This tool renders a PNG icon into a multi-size Windows icon
// resource (RT_ICON + RT_GROUP_ICON) and outputs rsrc_windows_<arch>.syso, so that
// explorer.exe and the taskbar can display the application icon.
//
// Usage (from the repository root):
//
//	go run ./scripts/winres
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
)

// iconSizes are the icon sizes (pixels) written into the executable, covering the common sizes
// used by Explorer, the taskbar and Alt-Tab.
var iconSizes = []int{16, 24, 32, 48, 64, 128, 256}

func main() {
	pngPath := flag.String("png", "icon.png", "source icon (square PNG)")
	outDir := flag.String("out", ".", "output directory (the main package directory; go build links its *.syso automatically)")
	arch := flag.String("arch", runtime.GOARCH, "target architecture: amd64 / arm64 / 386")
	flag.Parse()

	src, err := os.ReadFile(*pngPath)
	if err != nil {
		fail(err)
	}
	images, err := iconImages(src)
	if err != nil {
		fail(fmt.Errorf("parse icon %s: %w", *pngPath, err))
	}
	obj, err := resourceObject(images, *arch)
	if err != nil {
		fail(err)
	}
	path := filepath.Join(*outDir, "rsrc_windows_"+*arch+".syso")
	// Do not rewrite unchanged content: this keeps the file timestamp and lets the goreleaser build hook run repeatedly.
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, obj) {
		fmt.Printf("%s is up to date (%d sizes: %v)\n", path, len(images), iconSizes)
		return
	}
	if err := os.WriteFile(path, obj, 0o644); err != nil {
		fail(err)
	}
	fmt.Printf("generated %s (%d sizes: %v)\n", path, len(images), iconSizes)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "winres:", err)
	os.Exit(1)
}

// iconImages renders src as PNGs for each size in iconSizes.
func iconImages(src []byte) ([][]byte, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(src))
	if err != nil {
		return nil, err
	}
	if cfg.Width != cfg.Height {
		return nil, fmt.Errorf("icon must be square, got %dx%d", cfg.Width, cfg.Height)
	}
	img, err := png.Decode(bytes.NewReader(src))
	if err != nil {
		return nil, err
	}
	out := make([][]byte, len(iconSizes))
	for i, size := range iconSizes {
		var b bytes.Buffer
		if err := png.Encode(&b, resize(img, size)); err != nil {
			return nil, err
		}
		out[i] = b.Bytes()
	}
	return out, nil
}

// resize scales img to size×size: area averaging when shrinking, bilinear sampling when enlarging.
func resize(img image.Image, size int) *image.NRGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	if w == 0 || h == 0 {
		return dst
	}
	sx, sy := float64(w)/float64(size), float64(h)/float64(size)
	at := func(x, y int) (float64, float64, float64, float64) {
		c := color.NRGBAModel.Convert(img.At(b.Min.X+min(max(x, 0), w-1), b.Min.Y+min(max(y, 0), h-1))).(color.NRGBA)
		a := float64(c.A)
		// Premultiply alpha to keep transparent pixels from darkening edges.
		return float64(c.R) * a, float64(c.G) * a, float64(c.B) * a, a
	}
	for y := range size {
		for x := range size {
			var r, g, bl, a, n float64
			if sx >= 1 {
				x0, x1 := int(float64(x)*sx), max(int(float64(x+1)*sx), int(float64(x)*sx)+1)
				y0, y1 := int(float64(y)*sy), max(int(float64(y+1)*sy), int(float64(y)*sy)+1)
				for yy := y0; yy < y1; yy++ {
					for xx := x0; xx < x1; xx++ {
						cr, cg, cb, ca := at(xx, yy)
						r, g, bl, a, n = r+cr, g+cg, bl+cb, a+ca, n+1
					}
				}
			} else {
				fx, fy := (float64(x)+0.5)*sx-0.5, (float64(y)+0.5)*sy-0.5
				x0, y0 := int(fx), int(fy)
				dx, dy := fx-float64(x0), fy-float64(y0)
				for _, s := range [4]struct {
					x, y int
					wt   float64
				}{{x0, y0, (1 - dx) * (1 - dy)}, {x0 + 1, y0, dx * (1 - dy)}, {x0, y0 + 1, (1 - dx) * dy}, {x0 + 1, y0 + 1, dx * dy}} {
					cr, cg, cb, ca := at(s.x, s.y)
					r, g, bl, a, n = r+cr*s.wt, g+cg*s.wt, bl+cb*s.wt, a+ca*s.wt, n+s.wt
				}
			}
			if a == 0 {
				continue
			}
			dst.SetNRGBA(x, y, color.NRGBA{
				R: uint8(r/a + 0.5),
				G: uint8(g/a + 0.5),
				B: uint8(bl/a + 0.5),
				A: uint8(a/n + 0.5),
			})
		}
	}
	return dst
}

// resourceObject builds a COFF object file (.syso) containing the icon resources.
func resourceObject(images [][]byte, goarch string) ([]byte, error) {
	arch, ok := map[string]struct{ machine, relocation uint16 }{
		"amd64": {0x8664, 0x0003}, // IMAGE_REL_AMD64_ADDR32NB
		"arm64": {0xAA64, 0x0002}, // IMAGE_REL_ARM64_ADDR32NB
		"386":   {0x014C, 0x0007}, // IMAGE_REL_I386_DIR32NB
	}[goarch]
	if !ok {
		return nil, fmt.Errorf("generating Windows resources for %s is not supported", goarch)
	}
	machine, relocation := arch.machine, arch.relocation

	const (
		rtIcon      = 3
		rtGroupIcon = 14
	)
	res := map[uint16]map[uint16][]byte{
		rtIcon: {},
	}
	var group bytes.Buffer
	_ = binary.Write(&group, binary.LittleEndian, [3]uint16{0, 1, uint16(len(images))})
	for i, img := range images {
		id := uint16(i + 1)
		res[rtIcon][id] = img
		dim := byte(iconSizes[i])
		if iconSizes[i] >= 256 {
			dim = 0 // 0 means 256
		}
		group.Write([]byte{dim, dim, 0, 0})
		_ = binary.Write(&group, binary.LittleEndian, [2]uint16{1, 32})
		_ = binary.Write(&group, binary.LittleEndian, uint32(len(img)))
		_ = binary.Write(&group, binary.LittleEndian, id)
	}
	res[rtGroupIcon] = map[uint16][]byte{1: group.Bytes()}

	// Resource section: three-level directory (type, ID, language), data entries, then the data.
	// Directory entries point to subdirectories with section-relative offsets; addresses in data entries are computed via relocations.
	types := sortedKeys(res)
	dirSize := func(n int) int { return 16 + 8*n }
	size := dirSize(len(types))
	for _, t := range types {
		size += dirSize(len(res[t])) + len(res[t])*dirSize(1)
	}
	entriesAt := size
	count := 0
	for _, t := range types {
		count += len(res[t])
	}
	dataAt := entriesAt + 16*count

	raw := make([]byte, dataAt)
	le := binary.LittleEndian
	dir := func(at, n int) {
		le.PutUint16(raw[at+14:], uint16(n)) // NumberOfIdEntries
	}
	var relocs []uint32
	var data bytes.Buffer
	dir(0, len(types))
	next := dirSize(len(types))
	entry := entriesAt
	for i, t := range types {
		le.PutUint32(raw[16+8*i:], uint32(t))
		le.PutUint32(raw[16+8*i+4:], uint32(next)|0x80000000)
		ids := sortedKeys(res[t])
		idDir := next
		dir(idDir, len(ids))
		next += dirSize(len(ids))
		for j, id := range ids {
			le.PutUint32(raw[idDir+16+8*j:], uint32(id))
			le.PutUint32(raw[idDir+16+8*j+4:], uint32(next)|0x80000000)
			dir(next, 1)
			const langENUS = 0x0409
			le.PutUint32(raw[next+16:], langENUS)
			le.PutUint32(raw[next+20:], uint32(entry))
			next += dirSize(1)

			for data.Len()%8 != 0 {
				data.WriteByte(0)
			}
			le.PutUint32(raw[entry:], uint32(dataAt+data.Len())) // OffsetToData
			le.PutUint32(raw[entry+4:], uint32(len(res[t][id])))
			relocs = append(relocs, uint32(entry))
			entry += 16
			data.Write(res[t][id])
		}
	}
	raw = append(raw, data.Bytes()...)
	for len(raw)%4 != 0 {
		raw = append(raw, 0)
	}

	var out bytes.Buffer
	const headerSize, sectionHeaderSize = 20, 40
	rawAt := headerSize + sectionHeaderSize
	relocAt := rawAt + len(raw)
	symbolsAt := relocAt + 10*len(relocs)
	_ = binary.Write(&out, le, struct {
		Machine, Sections                   uint16
		Time, Symbols, SymbolCount          uint32
		OptionalHeaderSize, Characteristics uint16
	}{machine, 1, 0, uint32(symbolsAt), 1, 0, 0})
	_ = binary.Write(&out, le, struct {
		Name                                        [8]byte
		VirtualSize, VirtualAddress, RawSize, RawAt uint32
		RelocAt, LineNumbersAt                      uint32
		Relocs, LineNumbers                         uint16
		Characteristics                             uint32
	}{[8]byte{'.', 'r', 's', 'r', 'c'}, 0, 0, uint32(len(raw)), uint32(rawAt), uint32(relocAt), 0, uint16(len(relocs)), 0, 0x40000040})
	out.Write(raw)
	for _, r := range relocs {
		_ = binary.Write(&out, le, r)         // VirtualAddress
		_ = binary.Write(&out, le, uint32(0)) // symbol 0: the section itself
		_ = binary.Write(&out, le, relocation)
	}
	// Section symbol, followed by an empty string table.
	out.Write([]byte{'.', 'r', 's', 'r', 'c', 0, 0, 0})
	_ = binary.Write(&out, le, uint32(0)) // Value
	_ = binary.Write(&out, le, uint16(1)) // SectionNumber
	_ = binary.Write(&out, le, uint16(0)) // Type
	out.Write([]byte{3, 0})               // IMAGE_SYM_CLASS_STATIC, no auxiliary symbols
	_ = binary.Write(&out, le, uint32(4))
	return out.Bytes(), nil
}

// sortedKeys returns keys sorted by ascending ID (resource directory entries must be ordered).
func sortedKeys[V any](m map[uint16]V) []uint16 {
	keys := make([]uint16, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
