//go:build windows

package main

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"image"
	"math"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// This file drives Windows.Media.Ocr through the Windows Runtime with raw
// vtable calls, so the helper builds with CGO_ENABLED=0. The ABI slots and
// GUIDs follow the Windows SDK's generated headers (windows.media.ocr.idl,
// windows.globalization.idl, windows.graphics.imaging.idl and
// windows.storage.streams.idl). The same invocation strategy is used by
// github.com/LouYuanbo1/neru-core (MIT).

const (
	roInitMultithreaded = 1

	bitmapPixelFormatBgra8 = 87

	inspectableSlots = 6

	ocrEngineStaticsMaxImageDimension        = inspectableSlots + 0
	ocrEngineStaticsTryCreateFromLanguage    = inspectableSlots + 3
	ocrEngineStaticsTryCreateFromUserProfile = inspectableSlots + 4
	ocrEngineRecognizeAsync                  = inspectableSlots + 0
	ocrResultLines                           = inspectableSlots + 0
	ocrLineWords                             = inspectableSlots + 0
	ocrLineText                              = inspectableSlots + 1
	ocrWordBoundingRect                      = inspectableSlots + 0
	ocrWordText                              = inspectableSlots + 1
	languageFactoryCreateLanguage            = inspectableSlots + 0
	softwareBitmapFactoryCreate              = inspectableSlots + 0
	softwareBitmapCopyFromBuffer             = inspectableSlots + 11
	bufferFactoryCreate                      = inspectableSlots + 0
	bufferPutLength                          = inspectableSlots + 2
	asyncOperationGetResults                 = inspectableSlots + 2
	asyncInfoStatus                          = inspectableSlots + 1
	asyncInfoErrorCode                       = inspectableSlots + 2
	asyncInfoCancel                          = inspectableSlots + 3
	asyncInfoClose                           = inspectableSlots + 4
	vectorViewGetAt                          = inspectableSlots + 0
	vectorViewSize                           = inspectableSlots + 1
	bufferByteAccessBuffer                   = 3

	asyncStatusCompleted = 1
	asyncStatusCanceled  = 2
	asyncStatusError     = 3

	eInvalidArg = 0x80070057

	ocrTimeout = 30 * time.Second
)

var (
	combase = syscall.NewLazyDLL("combase.dll")

	procRoInitialize              = combase.NewProc("RoInitialize")
	procRoUninitialize            = combase.NewProc("RoUninitialize")
	procRoGetActivationFactory    = combase.NewProc("RoGetActivationFactory")
	procWindowsCreateString       = combase.NewProc("WindowsCreateString")
	procWindowsDeleteString       = combase.NewProc("WindowsDeleteString")
	procWindowsGetStringRawBuffer = combase.NewProc("WindowsGetStringRawBuffer")

	iidOcrEngineStatics      = mustGUID("{5BFFA85A-3384-3540-9940-699120D428A8}")
	iidLanguageFactory       = mustGUID("{9B0252AC-0C27-44F8-B792-9793FB66C63E}")
	iidSoftwareBitmapFactory = mustGUID("{C99FEB69-2D62-4D47-A6B3-4FDB6A07FDF8}")
	iidBufferFactory         = mustGUID("{71AF914D-C10F-484B-BC50-14BC623B3A27}")
	iidBufferByteAccess      = mustGUID("{905A0FEF-BC53-11DF-8C49-001E4FC686DA}")
	iidAsyncInfo             = mustGUID("{00000036-0000-0000-C000-000000000046}")
)

type guid struct {
	data1 uint32
	data2 uint16
	data3 uint16
	data4 [8]byte
}

func mustGUID(value string) guid {
	parsed, err := parseGUID(value)
	if err != nil {
		panic(err)
	}

	return parsed
}

func parseGUID(value string) (guid, error) {
	text := strings.TrimSpace(value)
	if strings.HasPrefix(text, "{") && strings.HasSuffix(text, "}") {
		text = text[1 : len(text)-1]
	}

	groups := strings.Split(text, "-")
	widths := [5]int{8, 4, 4, 4, 12}

	if len(groups) != len(widths) {
		return guid{}, fmt.Errorf("invalid GUID %q", value)
	}

	var raw [16]byte

	offset := 0

	for index, group := range groups {
		if len(group) != widths[index] {
			return guid{}, fmt.Errorf("invalid GUID %q", value)
		}

		if _, err := hex.Decode(raw[offset:offset+widths[index]/2], []byte(group)); err != nil {
			return guid{}, fmt.Errorf("invalid GUID %q: %w", value, err)
		}

		offset += widths[index] / 2
	}

	return guid{
		data1: binary.BigEndian.Uint32(raw[0:4]),
		data2: binary.BigEndian.Uint16(raw[4:6]),
		data3: binary.BigEndian.Uint16(raw[6:8]),
		data4: [8]byte(raw[8:16]),
	}, nil
}

//go:uintptrescapes
func winrtCall(this unsafe.Pointer, slot int, args ...uintptr) uintptr {
	if this == nil {
		return uintptr(0x80004003)
	}

	vtable := *(*unsafe.Pointer)(this)
	method := *(*uintptr)(unsafe.Add(vtable, uintptr(slot)*unsafe.Sizeof(uintptr(0))))

	full := make([]uintptr, 0, len(args)+1)
	full = append(full, uintptr(this))
	full = append(full, args...)

	result, _, _ := syscall.SyscallN(method, full...)

	return result
}

func releaseObject(this unsafe.Pointer) {
	if this != nil {
		winrtCall(this, 2)
	}
}

func winrtQuery(this unsafe.Pointer, iid *guid) (unsafe.Pointer, error) {
	var out unsafe.Pointer

	hresult := winrtCall(this, 0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if hresultFailed(hresult) || out == nil {
		return nil, hresultError("QueryInterface", hresult)
	}

	return out, nil
}

func hresultFailed(hresult uintptr) bool {
	return int32(hresult) < 0
}

func hresultError(operation string, hresult uintptr) error {
	return fmt.Errorf("%s failed: HRESULT %#08x", operation, uint32(hresult))
}

type hstring uintptr

func newHString(value string) (hstring, error) {
	utf16, err := syscall.UTF16FromString(value)
	if err != nil {
		return 0, err
	}

	var handle hstring

	hresult, _, _ := procWindowsCreateString.Call(
		uintptr(unsafe.Pointer(&utf16[0])),
		uintptr(len(utf16)-1),
		uintptr(unsafe.Pointer(&handle)),
	)
	if hresultFailed(hresult) {
		return 0, hresultError("WindowsCreateString", hresult)
	}

	return handle, nil
}

func (h hstring) String() string {
	if h == 0 {
		return ""
	}

	var length uint32

	ret, _, _ := procWindowsGetStringRawBuffer.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&length)),
	)
	if ret == 0 || length == 0 {
		return ""
	}

	buffer := *(**uint16)(unsafe.Pointer(&ret))

	return syscall.UTF16ToString(unsafe.Slice(buffer, int(length)))
}

func (h hstring) delete() {
	if h != 0 {
		_, _, _ = procWindowsDeleteString.Call(uintptr(h))
	}
}

func roInitialize() error {
	hresult, _, _ := procRoInitialize.Call(roInitMultithreaded)
	if hresultFailed(hresult) {
		return hresultError("RoInitialize", hresult)
	}

	return nil
}

func roUninitialize() {
	_, _, _ = procRoUninitialize.Call()
}

func activationFactory(className string, iid *guid) (unsafe.Pointer, error) {
	name, err := newHString(className)
	if err != nil {
		return nil, err
	}
	defer name.delete()

	var factory unsafe.Pointer

	hresult, _, _ := procRoGetActivationFactory.Call(
		uintptr(name),
		uintptr(unsafe.Pointer(iid)),
		uintptr(unsafe.Pointer(&factory)),
	)
	if hresultFailed(hresult) || factory == nil {
		return nil, hresultError("RoGetActivationFactory("+className+")", hresult)
	}

	return factory, nil
}

type vectorView struct{ ptr unsafe.Pointer }

func (v vectorView) size() (uint32, error) {
	var count uint32

	hresult := winrtCall(v.ptr, vectorViewSize, uintptr(unsafe.Pointer(&count)))
	if hresultFailed(hresult) {
		return 0, hresultError("IVectorView::get_Size", hresult)
	}

	return count, nil
}

func (v vectorView) at(index uint32) (unsafe.Pointer, error) {
	var item unsafe.Pointer

	hresult := winrtCall(v.ptr, vectorViewGetAt, uintptr(index), uintptr(unsafe.Pointer(&item)))
	if hresultFailed(hresult) || item == nil {
		return nil, hresultError("IVectorView::GetAt", hresult)
	}

	return item, nil
}

type winrtRect struct {
	X, Y, Width, Height float32
}

func recognize(img *image.RGBA, languages []string) ([]box, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if err := roInitialize(); err != nil {
		return nil, err
	}
	defer roUninitialize()

	statics, err := activationFactory("Windows.Media.Ocr.OcrEngine", &iidOcrEngineStatics)
	if err != nil {
		return nil, fmt.Errorf("Windows.Media.Ocr is unavailable: %w", err)
	}
	defer releaseObject(statics)

	var maxImage uint32

	hresult := winrtCall(statics, ocrEngineStaticsMaxImageDimension, uintptr(unsafe.Pointer(&maxImage)))
	if hresultFailed(hresult) || maxImage == 0 {
		return nil, hresultError("OcrEngine.MaxImageDimension", hresult)
	}

	engine, err := createEngine(statics, languages)
	if err != nil {
		return nil, err
	}
	defer releaseObject(engine)

	factor := downsampleFactor(img.Bounds(), int(maxImage))
	frame := img

	if factor > 1 {
		frame = downsample(img, factor)
	}

	bitmap, err := softwareBitmapFrom(frame)
	if err != nil {
		return nil, err
	}
	defer releaseObject(bitmap)

	result, err := recognizeBitmap(engine, bitmap)
	if err != nil {
		return nil, err
	}
	defer releaseObject(result)

	return collectBoxes(result, factor, img.Bounds())
}

func createEngine(statics unsafe.Pointer, languages []string) (unsafe.Pointer, error) {
	if len(languages) == 0 {
		var engine unsafe.Pointer

		hresult := winrtCall(statics, ocrEngineStaticsTryCreateFromUserProfile,
			uintptr(unsafe.Pointer(&engine)))
		if hresultFailed(hresult) {
			return nil, hresultError("OcrEngine.TryCreateFromUserProfileLanguages", hresult)
		}

		if engine != nil {
			return engine, nil
		}

		languages = []string{"en-US", "zh-Hans"}
	}

	for _, tag := range languages {
		engine, err := createEngineForTag(statics, tag)
		if err != nil {
			return nil, err
		}

		if engine != nil {
			return engine, nil
		}
	}

	return nil, fmt.Errorf(
		"no OCR language pack is installed for %s; install one via Settings > Time & Language > "+
			"Language & region > (language) > Language options > Basic typing",
		strings.Join(languages, ", "))
}

func createEngineForTag(statics unsafe.Pointer, tag string) (unsafe.Pointer, error) {
	language, err := languageFromTag(tag)
	if err != nil {
		return nil, err
	}
	defer releaseObject(language)

	var engine unsafe.Pointer

	hresult := winrtCall(statics, ocrEngineStaticsTryCreateFromLanguage,
		uintptr(language), uintptr(unsafe.Pointer(&engine)))
	if hresultFailed(hresult) {
		return nil, hresultError("OcrEngine.TryCreateFromLanguage("+tag+")", hresult)
	}

	if engine == nil {
		return nil, nil
	}

	return engine, nil
}

func languageFromTag(tag string) (unsafe.Pointer, error) {
	factory, err := activationFactory("Windows.Globalization.Language", &iidLanguageFactory)
	if err != nil {
		return nil, err
	}
	defer releaseObject(factory)

	name, err := newHString(tag)
	if err != nil {
		return nil, err
	}
	defer name.delete()

	var language unsafe.Pointer

	hresult := winrtCall(factory, languageFactoryCreateLanguage,
		uintptr(name), uintptr(unsafe.Pointer(&language)))
	if hresultFailed(hresult) || language == nil {
		if uint32(hresult) == eInvalidArg {
			return nil, fmt.Errorf("%q is not a language tag Windows recognizes", tag)
		}

		return nil, hresultError("Language.Create("+tag+")", hresult)
	}

	return language, nil
}

func recognizeBitmap(engine, bitmap unsafe.Pointer) (unsafe.Pointer, error) {
	var operation unsafe.Pointer

	hresult := winrtCall(engine, ocrEngineRecognizeAsync,
		uintptr(bitmap), uintptr(unsafe.Pointer(&operation)))
	if hresultFailed(hresult) || operation == nil {
		return nil, hresultError("OcrEngine.RecognizeAsync", hresult)
	}
	defer releaseObject(operation)

	info, err := winrtQuery(operation, &iidAsyncInfo)
	if err != nil {
		return nil, err
	}
	defer func() {
		winrtCall(info, asyncInfoClose)
		releaseObject(info)
	}()

	deadline := time.Now().Add(ocrTimeout)

	for {
		var status int32

		hresult = winrtCall(info, asyncInfoStatus, uintptr(unsafe.Pointer(&status)))
		if hresultFailed(hresult) {
			return nil, hresultError("IAsyncInfo.get_Status", hresult)
		}

		switch status {
		case asyncStatusCompleted:
			var result unsafe.Pointer

			hresult = winrtCall(operation, asyncOperationGetResults,
				uintptr(unsafe.Pointer(&result)))
			if hresultFailed(hresult) || result == nil {
				return nil, hresultError("IAsyncOperation.GetResults", hresult)
			}

			return result, nil
		case asyncStatusError:
			var code uintptr

			winrtCall(info, asyncInfoErrorCode, uintptr(unsafe.Pointer(&code)))

			return nil, hresultError("OcrEngine.RecognizeAsync", code)
		case asyncStatusCanceled:
			return nil, fmt.Errorf("the OCR engine canceled recognition")
		}

		if time.Now().After(deadline) {
			winrtCall(info, asyncInfoCancel)

			return nil, fmt.Errorf("OCR timed out after %s", ocrTimeout)
		}

		time.Sleep(time.Millisecond)
	}
}

func softwareBitmapFrom(img *image.RGBA) (unsafe.Pointer, error) {
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	byteCount := width * height * 4

	bufferFactory, err := activationFactory("Windows.Storage.Streams.Buffer", &iidBufferFactory)
	if err != nil {
		return nil, err
	}
	defer releaseObject(bufferFactory)

	var buffer unsafe.Pointer

	hresult := winrtCall(bufferFactory, bufferFactoryCreate,
		uintptr(byteCount), uintptr(unsafe.Pointer(&buffer)))
	if hresultFailed(hresult) || buffer == nil {
		return nil, hresultError("Buffer.Create", hresult)
	}
	defer releaseObject(buffer)

	byteAccess, err := winrtQuery(buffer, &iidBufferByteAccess)
	if err != nil {
		return nil, err
	}
	defer releaseObject(byteAccess)

	var pixels unsafe.Pointer

	hresult = winrtCall(byteAccess, bufferByteAccessBuffer, uintptr(unsafe.Pointer(&pixels)))
	if hresultFailed(hresult) || pixels == nil {
		return nil, hresultError("IBufferByteAccess.Buffer", hresult)
	}

	dst := unsafe.Slice((*byte)(pixels), byteCount)

	for y := 0; y < height; y++ {
		source := img.Pix[img.PixOffset(bounds.Min.X, bounds.Min.Y+y):]
		row := source[:width*4]
		out := dst[y*width*4:]

		for offset := 0; offset < len(row); offset += 4 {
			out[offset] = row[offset+2]
			out[offset+1] = row[offset+1]
			out[offset+2] = row[offset]
			out[offset+3] = 0xFF
		}
	}

	hresult = winrtCall(buffer, bufferPutLength, uintptr(byteCount))
	if hresultFailed(hresult) {
		return nil, hresultError("IBuffer.put_Length", hresult)
	}

	bitmapFactory, err := activationFactory(
		"Windows.Graphics.Imaging.SoftwareBitmap", &iidSoftwareBitmapFactory)
	if err != nil {
		return nil, err
	}
	defer releaseObject(bitmapFactory)

	var bitmap unsafe.Pointer

	hresult = winrtCall(bitmapFactory, softwareBitmapFactoryCreate,
		uintptr(bitmapPixelFormatBgra8), uintptr(width), uintptr(height),
		uintptr(unsafe.Pointer(&bitmap)))
	if hresultFailed(hresult) || bitmap == nil {
		return nil, hresultError("SoftwareBitmap.Create", hresult)
	}

	hresult = winrtCall(bitmap, softwareBitmapCopyFromBuffer, uintptr(buffer))
	if hresultFailed(hresult) {
		releaseObject(bitmap)

		return nil, hresultError("SoftwareBitmap.CopyFromBuffer", hresult)
	}

	return bitmap, nil
}

func collectBoxes(result unsafe.Pointer, factor int, bounds image.Rectangle) ([]box, error) {
	var linesPtr unsafe.Pointer

	hresult := winrtCall(result, ocrResultLines, uintptr(unsafe.Pointer(&linesPtr)))
	if hresultFailed(hresult) || linesPtr == nil {
		return nil, hresultError("OcrResult.Lines", hresult)
	}
	defer releaseObject(linesPtr)

	lines := vectorView{ptr: linesPtr}

	count, err := lines.size()
	if err != nil {
		return nil, err
	}

	boxes := make([]box, 0, count)

	for index := uint32(0); index < count; index++ {
		line, lineErr := lines.at(index)
		if lineErr != nil {
			return nil, lineErr
		}

		text := inspectableText(line, ocrLineText)
		lineBounds, boundsErr := lineRectangle(line, factor, bounds)
		releaseObject(line)

		if boundsErr != nil {
			return nil, boundsErr
		}

		if text == "" || lineBounds.Empty() {
			continue
		}

		boxes = append(boxes, box{
			Text:       text,
			X:          float64(lineBounds.Min.X),
			Y:          float64(lineBounds.Min.Y),
			Width:      float64(lineBounds.Dx()),
			Height:     float64(lineBounds.Dy()),
			Confidence: 1,
		})
	}

	return boxes, nil
}

func lineRectangle(line unsafe.Pointer, factor int, bounds image.Rectangle) (image.Rectangle, error) {
	var wordsPtr unsafe.Pointer

	hresult := winrtCall(line, ocrLineWords, uintptr(unsafe.Pointer(&wordsPtr)))
	if hresultFailed(hresult) || wordsPtr == nil {
		return image.Rectangle{}, nil
	}
	defer releaseObject(wordsPtr)

	words := vectorView{ptr: wordsPtr}

	count, err := words.size()
	if err != nil {
		return image.Rectangle{}, err
	}

	var out image.Rectangle

	for index := uint32(0); index < count; index++ {
		word, wordErr := words.at(index)
		if wordErr != nil {
			return image.Rectangle{}, wordErr
		}

		var rect winrtRect

		hresult = winrtCall(word, ocrWordBoundingRect, uintptr(unsafe.Pointer(&rect)))
		releaseObject(word)

		if hresultFailed(hresult) {
			return image.Rectangle{}, hresultError("OcrWord.BoundingRect", hresult)
		}

		out = unionBounds(out, wordBounds(rect, factor, bounds))
	}

	return out, nil
}

func inspectableText(this unsafe.Pointer, slot int) string {
	var text hstring

	hresult := winrtCall(this, slot, uintptr(unsafe.Pointer(&text)))
	if hresultFailed(hresult) {
		return ""
	}
	defer text.delete()

	return strings.TrimSpace(text.String())
}

func wordBounds(rect winrtRect, factor int, img image.Rectangle) image.Rectangle {
	scale := float64(factor)
	left := float64(rect.X) * scale
	top := float64(rect.Y) * scale
	right := float64(rect.X+rect.Width) * scale
	bottom := float64(rect.Y+rect.Height) * scale

	if !finite(left) || !finite(top) || !finite(right) || !finite(bottom) {
		return image.Rectangle{}
	}

	return image.Rect(
		int(math.Round(left)),
		int(math.Round(top)),
		int(math.Round(right)),
		int(math.Round(bottom)),
	).Add(img.Min).Intersect(img)
}

func unionBounds(box, add image.Rectangle) image.Rectangle {
	if add.Empty() {
		return box
	}

	if box.Empty() {
		return add
	}

	return box.Union(add)
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func downsampleFactor(img image.Rectangle, maxDimension int) int {
	if maxDimension <= 0 {
		return 1
	}

	longest := max(img.Dx(), img.Dy())
	if longest <= maxDimension {
		return 1
	}

	return (longest + maxDimension - 1) / maxDimension
}

func downsample(img *image.RGBA, factor int) *image.RGBA {
	bounds := img.Bounds()
	width, height := bounds.Dx()/factor, bounds.Dy()/factor
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	block := factor * factor

	for row := 0; row < height; row++ {
		for column := 0; column < width; column++ {
			var sum [4]int

			for dy := 0; dy < factor; dy++ {
				offset := img.PixOffset(bounds.Min.X+column*factor, bounds.Min.Y+row*factor+dy)

				for dx := 0; dx < factor; dx++ {
					px := img.Pix[offset+dx*4 : offset+dx*4+4]

					for channel := 0; channel < 4; channel++ {
						sum[channel] += int(px[channel])
					}
				}
			}

			dst := out.PixOffset(column, row)

			for channel := 0; channel < 4; channel++ {
				out.Pix[dst+channel] = byte(sum[channel] / block)
			}
		}
	}

	return out
}
