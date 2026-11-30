//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	comdlg32 = syscall.NewLazyDLL("comdlg32.dll")

	createWindow     = user32.NewProc("CreateWindowExW")
	registerClass    = user32.NewProc("RegisterClassExW")
	defWindowProc    = user32.NewProc("DefWindowProcW")
	destroyWindow    = user32.NewProc("DestroyWindow")
	showWindow       = user32.NewProc("ShowWindow")
	getMessage       = user32.NewProc("GetMessageW")
	postMessage      = user32.NewProc("PostMessageW")
	postQuitMessage  = user32.NewProc("PostQuitMessage")
	translateMessage = user32.NewProc("TranslateMessage")
	dispatchMessage  = user32.NewProc("DispatchMessageW")
	isDialogMessage  = user32.NewProc("IsDialogMessageW")
	getKeyState      = user32.NewProc("GetKeyState")
	sendMessage      = user32.NewProc("SendMessageW")
	setWindowText    = user32.NewProc("SetWindowTextW")
	getWindowText    = user32.NewProc("GetWindowTextW")
	getTextLength    = user32.NewProc("GetWindowTextLengthW")
	getClientRect    = user32.NewProc("GetClientRect")
	setWindowPos     = user32.NewProc("SetWindowPos")
	moveWindow       = user32.NewProc("MoveWindow")
	enableWindow     = user32.NewProc("EnableWindow")
	setFocus         = user32.NewProc("SetFocus")
	messageBox       = user32.NewProc("MessageBoxW")
	loadIcon         = user32.NewProc("LoadIconW")
	loadCursor       = user32.NewProc("LoadCursorW")
	beginPaint       = user32.NewProc("BeginPaint")
	endPaint         = user32.NewProc("EndPaint")
	fillRect         = user32.NewProc("FillRect")
	invalidateRect   = user32.NewProc("InvalidateRect")
	setProcessDPI    = user32.NewProc("SetProcessDpiAwarenessContext")
	getWindowDPI     = user32.NewProc("GetDpiForWindow")
	getModuleHandle  = kernel32.NewProc("GetModuleHandleW")
	createSolidBrush = gdi32.NewProc("CreateSolidBrush")
	createFont       = gdi32.NewProc("CreateFontW")
	deleteGDIObject  = gdi32.NewProc("DeleteObject")
	setBkMode        = gdi32.NewProc("SetBkMode")
	setTextColor     = gdi32.NewProc("SetTextColor")
	dragAcceptFiles  = shell32.NewProc("DragAcceptFiles")
	dragQueryFile    = shell32.NewProc("DragQueryFileW")
	dragFinish       = shell32.NewProc("DragFinish")
	getOpenFileName  = comdlg32.NewProc("GetOpenFileNameW")
	getSaveFileName  = comdlg32.NewProc("GetSaveFileNameW")
	commDlgError     = comdlg32.NewProc("CommDlgExtendedError")
)

const (
	appTitle      = "Groundwork Save Editor"
	saveExtension = ".groundwork-simulator"

	wmDestroy       = 0x0002
	wmSize          = 0x0005
	wmSetFont       = 0x0030
	wmSetRedraw     = 0x000B
	wmClose         = 0x0010
	wmEraseBkgnd    = 0x0014
	wmGetMinMaxInfo = 0x0024
	wmPaint         = 0x000F
	wmKeyDown       = 0x0100
	wmCommand       = 0x0111
	wmCtlColor      = 0x0138
	wmDropFiles     = 0x0233
	wmDPIChanged    = 0x02E0
	wmSaveIO        = 0x8021

	wsVisible    = 0x10000000
	wsChild      = 0x40000000
	wsTabStop    = 0x00010000
	wsVScroll    = 0x00200000
	wsHScroll    = 0x00100000
	wsOverlapped = 0x00CF0000

	lbAddString  = 0x0180
	lbReset      = 0x0184
	lbSetCurrent = 0x0186
	lbGetCurrent = 0x0188
	lbSetExtent  = 0x0194
	cbAddString  = 0x0143
	cbGetCurrent = 0x0147
	cbReset      = 0x014B
	cbSetCurrent = 0x014E
	emCueBanner  = 0x1501
	emReadOnly   = 0x00CF
	emLimitText  = 0x00C5
	emSetSel     = 0x00B1

	idOpen     = 101
	idFind     = 102
	idSearch   = 103
	idFields   = 104
	idValue    = 105
	idApply    = 106
	idReset    = 107
	idSave     = 108
	idCategory = 109

	colorCanvas    = 0x00F7F6F2
	colorPanel     = 0x00FFFFFF
	colorHeader    = 0x00412C18
	colorHeaderInk = 0x00F8F2E9
	colorHeaderDim = 0x00E9D8C4
	colorInk       = 0x00382B20
	colorMuted     = 0x0066584B
	colorAccent    = 0x00645D13
	colorError     = 0x0031289A
	colorLine      = 0x00E7DFD7
)

type point struct{ X, Y int32 }
type rect struct{ Left, Top, Right, Bottom int32 }

type winMessage struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Point   point
	Private uint32
}

type winClass struct {
	Size, Style            uint32
	WndProc                uintptr
	ClsExtra, WndExtra     int32
	Instance, Icon, Cursor uintptr
	Background, Menu       uintptr
	Class                  *uint16
	SmallIcon              uintptr
}

type paintStruct struct {
	DC        uintptr
	Erase     int32
	Paint     rect
	Restore   int32
	IncUpdate int32
	Reserved  [32]byte
}

type minMaxInfo struct {
	Reserved, MaxSize, MaxPos, MinTrackSize, MaxTrackSize point
}

type openFileName struct {
	Size          uint32
	Owner         uintptr
	Instance      uintptr
	Filter        *uint16
	CustomFilter  *uint16
	MaxCustFilter uint32
	FilterIndex   uint32
	File          *uint16
	MaxFile       uint32
	FileTitle     *uint16
	MaxFileTitle  uint32
	InitialDir    *uint16
	Title         *uint16
	Flags         uint32
	FileOffset    uint16
	FileExt       uint16
	DefaultExt    *uint16
	CustData      uintptr
	Hook          uintptr
	TemplateName  *uint16
	Reserved      unsafe.Pointer
	ReservedInt   uint32
	FlagsEx       uint32
}

type textStyle struct {
	color uintptr
	brush uintptr
}

type saveIOResult struct {
	save   *Save
	path   string
	export bool
	err    error
}

type editorWindow struct {
	hwnd, instance uintptr
	dpi            int
	brushes        map[uintptr]uintptr
	fonts          map[string]uintptr
	texts          map[uintptr]textStyle
	fontFor        map[uintptr]string

	title, subtitle, sourceName                   uintptr
	openButton, findButton                        uintptr
	fieldsTitle, search, category, list, noFields uintptr
	fieldGroup, fieldName, fieldDesc              uintptr
	valueLabel, value, apply, reset               uintptr
	status, saveButton, slotNote                  uintptr

	save       *Save
	source     string
	lastExport string
	fields     []Field
	groups     []string
	visible    []int
	selection  int
	drafts     map[string]string
	dirty      bool
	busy       bool
	updating   bool
	result     chan saveIOResult
}

var app *editorWindow

func main() {
	runtime.LockOSThread()
	if setProcessDPI.Find() == nil {
		setProcessDPI.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2
	}
	instance, _, _ := getModuleHandle.Call(0)
	app = &editorWindow{
		instance: instance, dpi: 96, selection: -1,
		brushes: make(map[uintptr]uintptr), fonts: make(map[string]uintptr),
		texts: make(map[uintptr]textStyle), fontFor: make(map[uintptr]string),
		drafts: make(map[string]string), result: make(chan saveIOResult, 1),
	}
	if err := app.run(); err != nil {
		app.alert(err.Error())
		os.Exit(1)
	}
}

func (app *editorWindow) run() error {
	icon, _, _ := loadIcon.Call(app.instance, 1)
	if icon == 0 {
		icon, _, _ = loadIcon.Call(0, 32512)
	}
	cursor, _, _ := loadCursor.Call(0, 32512)
	className := wide("GroundworkSaveEditorWindow")
	class := winClass{
		Style: 0x0003, WndProc: syscall.NewCallback(windowProc), Instance: app.instance,
		Icon: icon, SmallIcon: icon, Cursor: cursor, Class: className,
	}
	class.Size = uint32(unsafe.Sizeof(class))
	if result, _, err := registerClass.Call(uintptr(unsafe.Pointer(&class))); result == 0 {
		return fmt.Errorf("Create window class: %w", err)
	}
	hwnd, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(wide(appTitle))), wsOverlapped|0x02000000,
		0x80000000, 0x80000000, 976, 692, 0, 0, app.instance, 0)
	if hwnd == 0 {
		return fmt.Errorf("Create editor window: %w", err)
	}
	app.hwnd = hwnd
	if getWindowDPI.Find() == nil {
		if dpi, _, _ := getWindowDPI.Call(hwnd); dpi > 0 {
			app.dpi = int(dpi)
		}
	}
	if app.dpi != 96 {
		setWindowPos.Call(hwnd, 0, 0, 0, uintptr(app.px(976)), uintptr(app.px(692)), 0x0016)
	}
	app.createControls()
	app.layout()
	app.setStatus("Open a save to begin.", false)
	app.enableControls()
	dragAcceptFiles.Call(hwnd, 1)
	showWindow.Call(hwnd, 5)
	setFocus.Call(app.openButton)
	if len(os.Args) > 1 {
		app.openPath(os.Args[1])
	}

	var message winMessage
	for {
		result, _, err := getMessage.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		switch int32(result) {
		case 0:
			for _, font := range app.fonts {
				deleteGDIObject.Call(font)
			}
			for _, brush := range app.brushes {
				deleteGDIObject.Call(brush)
			}
			return nil
		case -1:
			return fmt.Errorf("Read Windows message: %w", err)
		}
		if app.shortcut(message) {
			continue
		}
		if handled, _, _ := isDialogMessage.Call(hwnd, uintptr(unsafe.Pointer(&message))); handled == 0 {
			translateMessage.Call(uintptr(unsafe.Pointer(&message)))
			dispatchMessage.Call(uintptr(unsafe.Pointer(&message)))
		}
	}
}

func windowProc(hwnd uintptr, message uint32, wparam, lparam uintptr) uintptr {
	switch message {
	case wmDestroy:
		postQuitMessage.Call(0)
		return 0
	case wmClose:
		if !app.busy && app.confirmDiscard("close the editor") {
			destroyWindow.Call(hwnd)
		}
		return 0
	case wmGetMinMaxInfo:
		info := (*minMaxInfo)(unsafe.Pointer(lparam))
		info.MinTrackSize.X = int32(app.px(770))
		info.MinTrackSize.Y = int32(app.px(606))
		return 0
	case wmSize:
		if app.title != 0 && wparam != 1 {
			app.layout()
		}
		return 0
	case wmDPIChanged:
		app.dpi = int(wparam & 0xffff)
		suggested := (*rect)(unsafe.Pointer(lparam))
		setWindowPos.Call(hwnd, 0, uintptr(suggested.Left), uintptr(suggested.Top), uintptr(suggested.Right-suggested.Left), uintptr(suggested.Bottom-suggested.Top), 0x0014)
		app.updateFonts()
		app.layout()
		return 0
	case wmEraseBkgnd:
		return 1
	case wmPaint:
		app.paint(hwnd)
		return 0
	case wmCtlColor:
		if style, ok := app.texts[lparam]; ok {
			setTextColor.Call(wparam, style.color)
			setBkMode.Call(wparam, 1)
			return style.brush
		}
	case wmCommand:
		app.command(int(wparam&0xffff), int((wparam>>16)&0xffff))
		return 0
	case wmDropFiles:
		app.drop(wparam)
		return 0
	case wmSaveIO:
		app.finishIO(<-app.result)
		return 0
	}
	result, _, _ := defWindowProc.Call(hwnd, uintptr(message), wparam, lparam)
	return result
}

func (app *editorWindow) createControls() {
	app.title = app.label(appTitle, "hero", colorHeaderInk, colorHeader, 0)
	app.subtitle = app.label("Drop a Groundwork Simulator save or a folder here.", "body", colorHeaderDim, colorHeader, 0)
	app.sourceName = app.label("No save open", "body", colorMuted, colorCanvas, 0x8000)
	app.openButton = app.control("BUTTON", "Open Save…", wsTabStop, 0, idOpen, "button")
	app.findButton = app.control("BUTTON", "Find Game Saves…", wsTabStop, 0, idFind, "body")
	app.fieldsTitle = app.label("Save fields", "heading", colorInk, colorPanel, 0)
	app.search = app.control("EDIT", "", wsTabStop|0x0080, 0x00000200, idSearch, "body")
	sendMessage.Call(app.search, emCueBanner, 1, uintptr(unsafe.Pointer(wide("Search fields"))))
	app.category = app.control("COMBOBOX", "", wsTabStop|wsVScroll|3, 0, idCategory, "body")
	app.loadCategories()
	app.list = app.control("LISTBOX", "", wsTabStop|wsVScroll|wsHScroll|0x0101, 0x00000200, idFields, "body")
	app.noFields = app.label("Open a save to see its fields.", "body", colorMuted, colorPanel, 0)
	app.fieldGroup = app.label("", "group", colorAccent, colorPanel, 0)
	app.fieldName = app.label("No field selected", "heading", colorInk, colorPanel, 0)
	app.fieldDesc = app.label("Open a save, then select a field to edit.", "body", colorMuted, colorPanel, 0)
	app.valueLabel = app.label("Value", "button", colorInk, colorPanel, 0)
	app.value = app.control("EDIT", "", wsTabStop|0x0080, 0x00000200, idValue, "body")
	sendMessage.Call(app.value, emLimitText, 262144, 0)
	app.apply = app.control("BUTTON", "Apply Change", wsTabStop, 0, idApply, "button")
	app.reset = app.control("BUTTON", "Discard Entry", wsTabStop, 0, idReset, "body")
	app.slotNote = app.label("Close the game before replacing a slot. Back up the original and keep its filename.", "body", colorMuted, colorPanel, 0)
	app.status = app.label("", "body", colorMuted, colorCanvas, 0)
	app.saveButton = app.control("BUTTON", "Save Edited Copy…", wsTabStop, 0, idSave, "button")
	app.updateFonts()
	app.displaySelection()
}

func (app *editorWindow) label(text, font string, color, background, style uintptr) uintptr {
	handle := app.control("STATIC", text, style, 0, 0, font)
	app.texts[handle] = textStyle{color: color, brush: app.brush(background)}
	return handle
}

func (app *editorWindow) control(class, text string, style, exStyle uintptr, id int, font string) uintptr {
	handle, _, _ := createWindow.Call(exStyle, uintptr(unsafe.Pointer(wide(class))), uintptr(unsafe.Pointer(wide(text))), wsVisible|wsChild|style,
		0, 0, 0, 0, app.hwnd, uintptr(id), app.instance, 0)
	app.fontFor[handle] = font
	return handle
}

func (app *editorWindow) updateFonts() {
	newFonts := make(map[string]uintptr)
	for _, font := range []struct {
		key          string
		size, weight int
	}{
		{"hero", 31, 700}, {"heading", 21, 650}, {"group", 14, 700}, {"button", 15, 650}, {"body", 15, 400},
	} {
		face, _, _ := createFont.Call(uintptr(-app.px(font.size)), 0, 0, 0, uintptr(font.weight),
			0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(wide("Segoe UI"))))
		newFonts[font.key] = face
	}
	for handle, key := range app.fontFor {
		sendMessage.Call(handle, wmSetFont, newFonts[key], 1)
	}
	for _, font := range app.fonts {
		deleteGDIObject.Call(font)
	}
	app.fonts = newFonts
}

func (app *editorWindow) px(v int) int { return (v*app.dpi + 48) / 96 }

func (app *editorWindow) place(handle uintptr, x, y, width, height int) {
	moveWindow.Call(handle, uintptr(app.px(x)), uintptr(app.px(y)), uintptr(app.px(max(0, width))), uintptr(app.px(max(0, height))), 1)
}

func (app *editorWindow) clientSize(hwnd uintptr) (int, int) {
	var bounds rect
	getClientRect.Call(hwnd, uintptr(unsafe.Pointer(&bounds)))
	return int(bounds.Right) * 96 / app.dpi, int(bounds.Bottom) * 96 / app.dpi
}

func (app *editorWindow) layout() {
	width, height := app.clientSize(app.hwnd)
	leftWidth := min(386, max(308, width*40/100))
	detailLeft := leftWidth + 48
	detailWidth := width - detailLeft - 22
	footerTop := height - 60
	app.place(app.title, 22, 17, width-325, 42)
	app.place(app.subtitle, 24, 66, width-325, 23)
	app.place(app.openButton, width-295, 35, 112, 34)
	app.place(app.findButton, width-174, 35, 151, 34)
	app.place(app.sourceName, 24, 119, width-48, 22)
	app.place(app.fieldsTitle, 38, 166, leftWidth-30, 30)
	app.place(app.search, 38, 204, leftWidth-28, 30)
	app.place(app.category, 38, 243, leftWidth-28, 220)
	app.place(app.list, 38, 284, leftWidth-28, footerTop-303)
	app.place(app.noFields, 41, 286, leftWidth-34, 42)
	app.place(app.fieldGroup, detailLeft+17, 170, detailWidth-33, 22)
	app.place(app.fieldName, detailLeft+17, 197, detailWidth-33, 48)
	app.place(app.fieldDesc, detailLeft+17, 251, detailWidth-33, 70)
	app.place(app.valueLabel, detailLeft+17, 326, detailWidth-33, 22)
	app.place(app.value, detailLeft+17, 354, detailWidth-33, 32)
	app.place(app.apply, detailLeft+17, 400, 129, 32)
	app.place(app.reset, detailLeft+154, 400, 108, 32)
	app.place(app.slotNote, detailLeft+17, footerTop-62, detailWidth-33, 48)
	app.place(app.status, 24, footerTop+15, width-228, 40)
	app.place(app.saveButton, width-193, footerTop+11, 169, 34)
	invalidateRect.Call(app.hwnd, 0, 0)
}

func (app *editorWindow) brush(color uintptr) uintptr {
	if app.brushes[color] == 0 {
		brush, _, _ := createSolidBrush.Call(color)
		app.brushes[color] = brush
	}
	return app.brushes[color]
}

func (app *editorWindow) paint(hwnd uintptr) {
	var info paintStruct
	dc, _, _ := beginPaint.Call(hwnd, uintptr(unsafe.Pointer(&info)))
	width, height := app.clientSize(hwnd)
	leftWidth := min(386, max(308, width*40/100))
	paintRect := func(left, top, right, bottom int, color uintptr) {
		bounds := rect{int32(app.px(left)), int32(app.px(top)), int32(app.px(right) + 1), int32(app.px(bottom) + 1)}
		fillRect.Call(dc, uintptr(unsafe.Pointer(&bounds)), app.brush(color))
	}
	paintRect(0, 0, width, height, colorCanvas)
	paintRect(0, 0, width, 104, colorHeader)
	paintRect(22, 152, leftWidth+22, height-61, colorLine)
	paintRect(23, 153, leftWidth+21, height-62, colorPanel)
	paintRect(leftWidth+48, 152, width-22, height-61, colorLine)
	paintRect(leftWidth+49, 153, width-23, height-62, colorPanel)
	endPaint.Call(hwnd, uintptr(unsafe.Pointer(&info)))
}

func (app *editorWindow) shortcut(message winMessage) bool {
	if message.Message != wmKeyDown || app.busy {
		return false
	}
	state, _, _ := getKeyState.Call(0x11)
	if state&0x8000 != 0 {
		switch message.WParam {
		case 'O':
			app.browse(false)
		case 'S':
			app.export()
		case 'F':
			setFocus.Call(app.search)
		default:
			return false
		}
		return true
	}
	if message.WParam == 0x0d {
		switch message.Hwnd {
		case app.value:
			app.applyCurrent()
		case app.search:
			setFocus.Call(app.list)
		case app.list:
			setFocus.Call(app.value)
		default:
			return false
		}
		return true
	}
	return false
}

func (app *editorWindow) command(id, code int) {
	if app.updating || app.busy {
		return
	}
	switch id {
	case idOpen:
		app.browse(false)
	case idFind:
		app.browse(true)
	case idSearch:
		if code == 0x0300 { // EN_CHANGE
			app.refreshList("")
		}
	case idCategory:
		if code == 1 { // CBN_SELCHANGE
			app.refreshList("")
		}
	case idFields:
		if code == 1 { // LBN_SELCHANGE
			index, _, _ := sendMessage.Call(app.list, lbGetCurrent, 0, 0)
			if index < uintptr(len(app.visible)) {
				app.selection = app.visible[index]
				app.displaySelection()
			}
		}
	case idValue:
		if code == 0x0300 && app.selection >= 0 {
			field := app.fields[app.selection]
			if !field.ReadOnly {
				value := controlText(app.value)
				if field.Value == value {
					delete(app.drafts, field.ID)
				} else {
					app.drafts[field.ID] = value
				}
				app.enableControls()
			}
		}
	case idApply:
		app.applyCurrent()
	case idReset:
		if app.selection >= 0 {
			delete(app.drafts, app.fields[app.selection].ID)
			app.displaySelection()
		}
	case idSave:
		app.export()
	}
}

func (app *editorWindow) drop(dropHandle uintptr) {
	defer dragFinish.Call(dropHandle)
	if app.busy {
		return
	}
	count, _, _ := dragQueryFile.Call(dropHandle, 0xffffffff, 0, 0)
	if count != 1 {
		app.alert("Drop one save file or one folder at a time.")
		return
	}
	length, _, _ := dragQueryFile.Call(dropHandle, 0, 0, 0)
	if length == 0 || length > 32767 {
		app.alert("Windows did not provide a readable path for the dropped save.")
		return
	}
	path := make([]uint16, length+1)
	dragQueryFile.Call(dropHandle, 0, uintptr(unsafe.Pointer(&path[0])), uintptr(len(path)))
	app.openPath(syscall.UTF16ToString(path))
}

func (app *editorWindow) openPath(path string) {
	if app.busy {
		return
	}
	if absolute, err := filepath.Abs(path); err == nil {
		path = absolute
	}
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		files, err := os.ReadDir(path)
		if err != nil {
			app.alert(fmt.Sprintf("Read %s: %v", path, err))
			return
		}
		var candidates []string
		for _, file := range files {
			if !file.IsDir() && strings.EqualFold(filepath.Ext(file.Name()), saveExtension) {
				candidates = append(candidates, file.Name())
			}
		}
		if len(candidates) == 1 {
			path = filepath.Join(path, candidates[0])
		} else {
			path = app.fileDialog(false, path, "")
			if path == "" {
				return
			}
		}
	}
	if !app.confirmDiscard("open another save") {
		return
	}
	app.busy = true
	app.setStatus("Opening "+filepath.Base(path)+"…", false)
	app.enableControls()
	go func() {
		save, err := OpenSave(path)
		app.result <- saveIOResult{save: save, path: path, err: err}
		postMessage.Call(app.hwnd, wmSaveIO, 0, 0)
	}()
}

func (app *editorWindow) finishIO(result saveIOResult) {
	app.busy = false
	if result.err != nil {
		action := "open this save"
		if result.export {
			action = "save the edited copy"
		}
		app.setStatus("Could not "+action+".", true)
		app.alert("Could not " + action + ".\r\n\r\n" + result.err.Error())
		app.enableControls()
		return
	}
	if result.export {
		app.dirty = false
		app.lastExport = result.path
		app.setStatus("Edited copy saved to "+result.path, false)
		app.enableControls()
		return
	}
	app.save = result.save
	app.source = result.path
	app.lastExport = ""
	app.fields = result.save.Fields()
	app.drafts = make(map[string]string)
	app.dirty = false
	app.selection = -1
	app.updating = true
	setText(app.search, "")
	app.updating = false
	setText(app.sourceName, app.source)
	setText(app.fieldsTitle, fmt.Sprintf("Save fields  (%d)", len(app.fields)))
	app.loadCategories()
	app.refreshList("balance")
	if note := app.save.SourceNotice(); note != "" {
		app.setStatus(note, true)
	} else {
		app.setStatus("Save opened. Select a field to edit.", false)
	}
	if app.selection >= 0 {
		setFocus.Call(app.value)
		sendMessage.Call(app.value, emSetSel, 0, ^uintptr(0))
	}
}

func (app *editorWindow) loadCategories() {
	app.groups = []string{"All categories"}
	seen := make(map[string]bool)
	for _, field := range app.fields {
		if field.Group != "" && !seen[field.Group] {
			app.groups = append(app.groups, field.Group)
			seen[field.Group] = true
		}
	}
	sendMessage.Call(app.category, cbReset, 0, 0)
	for _, group := range app.groups {
		sendMessage.Call(app.category, cbAddString, 0, uintptr(unsafe.Pointer(wide(group))))
	}
	sendMessage.Call(app.category, cbSetCurrent, 0, 0)
}

func (app *editorWindow) refreshList(preferred string) {
	if preferred == "" && app.selection >= 0 {
		preferred = app.fields[app.selection].ID
	}
	app.updating = true
	query := strings.ToLower(strings.TrimSpace(controlText(app.search)))
	category, _, _ := sendMessage.Call(app.category, cbGetCurrent, 0, 0)
	app.visible = app.visible[:0]
	app.selection = -1
	preferredRow, maxWidth := -1, 0
	sendMessage.Call(app.list, wmSetRedraw, 0, 0)
	sendMessage.Call(app.list, lbReset, 0, 0)
	for index, field := range app.fields {
		if category > 0 && category < uintptr(len(app.groups)) && app.groups[category] != field.Group {
			continue
		}
		if !strings.Contains(strings.ToLower(field.Label+" "+field.Group+" "+field.ID), query) {
			continue
		}
		if field.ID == preferred {
			preferredRow = len(app.visible)
		}
		app.visible = append(app.visible, index)
		value := listValueReplacer.Replace(field.Value)
		if draft, exists := app.drafts[field.ID]; exists {
			value = listValueReplacer.Replace(draft) + " *"
		}
		if runes := []rune(value); len(runes) > 70 {
			value = string(runes[:70]) + "…"
		}
		label := field.Label + "    ·    " + value
		maxWidth = max(maxWidth, len([]rune(label))*8)
		sendMessage.Call(app.list, lbAddString, 0, uintptr(unsafe.Pointer(wide(label))))
	}
	sendMessage.Call(app.list, lbSetExtent, uintptr(app.px(maxWidth)), 0)
	if len(app.visible) > 0 {
		selectedRow := max(0, preferredRow)
		app.selection = app.visible[selectedRow]
		sendMessage.Call(app.list, lbSetCurrent, uintptr(selectedRow), 0)
	}
	sendMessage.Call(app.list, wmSetRedraw, 1, 0)
	invalidateRect.Call(app.list, 0, 1)
	app.updating = false
	app.displaySelection()
}

var listValueReplacer = strings.NewReplacer("\r", " ", "\n", " ", "\t", " ")

func (app *editorWindow) displaySelection() {
	app.updating = true
	if app.selection < 0 {
		message := "Open a save to see its fields."
		detail := "Open a save, then select a field to edit."
		if app.save != nil {
			message = "No matching fields."
			detail = "Choose a different category or change the search."
			if len(app.fields) == 0 {
				message = "No supported fields in this save."
				detail = "This save contains no fields the editor can display."
			}
		}
		setText(app.noFields, message)
		setText(app.fieldGroup, "")
		setText(app.fieldName, "No field selected")
		setText(app.fieldDesc, detail)
		setText(app.valueLabel, "Value")
		setText(app.value, "")
		showWindow.Call(app.list, 0)
		showWindow.Call(app.noFields, 5)
	} else {
		field := app.fields[app.selection]
		detail := field.Description
		if detail == "" {
			detail = "Edit this field and apply the change."
		}
		if field.ReadOnly {
			detail += " This value is read-only."
		}
		setText(app.fieldGroup, field.Group)
		setText(app.fieldName, field.Label)
		setText(app.fieldDesc, detail)
		label := "Value"
		switch field.Kind {
		case "integer":
			label = "Value (whole number)"
		case "number":
			label = "Value (number)"
		case "boolean":
			label = "Value (true or false)"
		}
		setText(app.valueLabel, label)
		value := field.Value
		if draft, exists := app.drafts[field.ID]; exists {
			value = draft
		}
		setText(app.value, value)
		showWindow.Call(app.noFields, 0)
		showWindow.Call(app.list, 5)
	}
	app.updating = false
	app.enableControls()
}

func (app *editorWindow) enableControls() {
	editable := app.selection >= 0 && !app.fields[app.selection].ReadOnly
	changed := false
	if editable {
		_, changed = app.drafts[app.fields[app.selection].ID]
	}
	controls := map[uintptr]bool{
		app.openButton: !app.busy, app.findButton: !app.busy,
		app.search: !app.busy && app.save != nil, app.category: !app.busy && app.save != nil,
		app.list:  !app.busy && app.selection >= 0,
		app.value: !app.busy && app.selection >= 0, app.apply: !app.busy && changed,
		app.reset: !app.busy && changed, app.saveButton: !app.busy && app.save != nil && (app.dirty || len(app.drafts) > 0),
	}
	for handle, enabled := range controls {
		enableWindow.Call(handle, boolArg(enabled))
	}
	sendMessage.Call(app.value, emReadOnly, boolArg(!editable), 0)
}

func (app *editorWindow) applyCurrent() {
	if app.selection < 0 || app.busy {
		return
	}
	field := app.fields[app.selection]
	value, exists := app.drafts[field.ID]
	if !exists {
		return
	}
	if err := app.save.Set(field.ID, value); err != nil {
		app.setStatus("Check the value for "+field.Label+".", true)
		app.alert(err.Error())
		setFocus.Call(app.value)
		return
	}
	delete(app.drafts, field.ID)
	app.dirty = true
	app.fields = app.save.Fields()
	app.refreshList(field.ID)
	app.setStatus(field.Label+" updated. Save an edited copy to keep the change.", false)
}

func (app *editorWindow) export() {
	if app.busy || app.save == nil || (!app.dirty && len(app.drafts) == 0) {
		return
	}
	preferred := ""
	if app.selection >= 0 {
		preferred = app.fields[app.selection].ID
	}
	for _, field := range app.fields {
		value, exists := app.drafts[field.ID]
		if !exists {
			continue
		}
		if err := app.save.Set(field.ID, value); err != nil {
			app.fields = app.save.Fields()
			app.updating = true
			setText(app.search, "")
			sendMessage.Call(app.category, cbSetCurrent, 0, 0)
			app.updating = false
			app.refreshList(field.ID)
			app.setStatus("Check the value for "+field.Label+".", true)
			app.alert(field.Label + ": " + err.Error())
			setFocus.Call(app.value)
			return
		}
		delete(app.drafts, field.ID)
		app.dirty = true
	}
	app.fields = app.save.Fields()
	app.refreshList(preferred)
	directory, filename := app.exportDefault()
	destination := app.fileDialog(true, directory, filename)
	if destination == "" {
		return
	}
	if filepath.Ext(destination) == "" {
		destination += saveExtension
	}
	app.busy = true
	app.setStatus("Saving "+filepath.Base(destination)+"…", false)
	app.enableControls()
	save := app.save
	go func() {
		err := save.Export(destination)
		app.result <- saveIOResult{path: destination, export: true, err: err}
		postMessage.Call(app.hwnd, wmSaveIO, 0, 0)
	}()
}

func (app *editorWindow) exportDefault() (string, string) {
	dir := filepath.Dir(app.source)
	if app.lastExport != "" {
		dir = filepath.Dir(app.lastExport)
	}
	base := filepath.Base(app.source)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	name := stem + "-edited" + saveExtension
	for number := 2; number < 1000; number++ {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			break
		}
		name = fmt.Sprintf("%s-edited-%d%s", stem, number, saveExtension)
	}
	return dir, name
}

func (app *editorWindow) browse(findGame bool) {
	if app.busy {
		return
	}
	initialDir := ""
	if app.source != "" && !findGame {
		initialDir = filepath.Dir(app.source)
	} else {
		initialDir = gameSaveDirectory()
	}
	if findGame && initialDir == "" {
		app.setStatus("The default save folder was not found. Browse to your save file.", false)
	}
	if savePath := app.fileDialog(false, initialDir, ""); savePath != "" {
		app.openPath(savePath)
	}
}

func (app *editorWindow) fileDialog(export bool, initialDir, filename string) string {
	filter := utf16.Encode([]rune("Groundwork Simulator saves (*" + saveExtension + ")\x00*" + saveExtension + "\x00All files (*.*)\x00*.*\x00\x00"))
	buffer := make([]uint16, 32768)
	copy(buffer, utf16.Encode([]rune(filename)))
	dialog := openFileName{
		Owner: app.hwnd, Filter: &filter[0], File: &buffer[0], MaxFile: uint32(len(buffer)),
		FilterIndex: 1,
		Title:       wide("Open a Groundwork Simulator save"), Flags: 0x00080000 | 0x00000800 | 0x00001000 | 0x00000008,
	}
	if initialDir != "" {
		dialog.InitialDir = wide(initialDir)
	}
	dialog.Size = uint32(unsafe.Sizeof(dialog))
	var result uintptr
	if export {
		dialog.Title = wide("Save an edited copy")
		dialog.Flags = 0x00080000 | 0x00000800 | 0x00000008
		result, _, _ = getSaveFileName.Call(uintptr(unsafe.Pointer(&dialog)))
	} else {
		result, _, _ = getOpenFileName.Call(uintptr(unsafe.Pointer(&dialog)))
	}
	runtime.KeepAlive(dialog)
	if result == 0 {
		if code, _, _ := commDlgError.Call(); code != 0 {
			app.alert(fmt.Sprintf("Windows could not open the file picker (error %d).", code))
		}
		return ""
	}
	return syscall.UTF16ToString(buffer)
}

func gameSaveDirectory() string {
	var fallback string
	for _, env := range []string{"APPDATA", "LOCALAPPDATA"} {
		base := os.Getenv(env)
		if base == "" {
			continue
		}
		paths := []string{
			filepath.Join(base, "groundwork-simulator", "groundwork-simulator", "data", "saves", "slots"),
			filepath.Join(base, "com.groundwork-simulator.groundwork-simulator", "saves", "slots"),
		}
		for _, directory := range paths {
			files, err := os.ReadDir(directory)
			if err != nil {
				continue
			}
			if fallback == "" {
				fallback = directory
			}
			for _, file := range files {
				if !file.IsDir() && strings.EqualFold(filepath.Ext(file.Name()), saveExtension) {
					return directory
				}
			}
		}
	}
	return fallback
}

func (app *editorWindow) setStatus(message string, warning bool) {
	style := app.texts[app.status]
	style.color = colorMuted
	if warning {
		style.color = colorError
	}
	app.texts[app.status] = style
	setText(app.status, message)
	invalidateRect.Call(app.status, 0, 1)
}

func (app *editorWindow) confirmDiscard(nextAction string) bool {
	if !app.dirty && len(app.drafts) == 0 {
		return true
	}
	message := "Discard unsaved edits and " + nextAction + "?"
	choice, _, _ := messageBox.Call(app.hwnd, uintptr(unsafe.Pointer(wide(message))), uintptr(unsafe.Pointer(wide(appTitle))), 0x00000124)
	return choice == 6
}

func (app *editorWindow) alert(message string) {
	messageBox.Call(app.hwnd, uintptr(unsafe.Pointer(wide(message))), uintptr(unsafe.Pointer(wide(appTitle))), 0x00000030)
}

func controlText(handle uintptr) string {
	length, _, _ := getTextLength.Call(handle)
	if length == 0 {
		return ""
	}
	buffer := make([]uint16, length+1)
	getWindowText.Call(handle, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	return syscall.UTF16ToString(buffer)
}

func setText(handle uintptr, text string) {
	setWindowText.Call(handle, uintptr(unsafe.Pointer(wide(text))))
}

func wide(text string) *uint16 {
	pointer, _ := syscall.UTF16PtrFromString(strings.ReplaceAll(text, "\x00", "�"))
	return pointer
}

func boolArg(value bool) uintptr {
	if value {
		return 1
	}
	return 0
}
