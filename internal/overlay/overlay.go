// Package overlay shows a captured screen, lets the user pick a part of it,
// and edits what they picked before it leaves the window.
package overlay

import (
	"errors"
	"fmt"
	"image"
	"image/draw"
	"math"
	"runtime"
	"slices"
	"strconv"
	"time"

	"github.com/douglarek/kacha/internal/editor"
	"github.com/douglarek/kacha/internal/region"
	"github.com/douglarek/kacha/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ErrCanceled reports that the user closed the window without keeping a
// capture.
var ErrCanceled = errors.New("kacha: canceled")

// Choice is the button the user finished with.
type Choice uint8

const (
	// ChoiceBoth saves and copies, as the command line asks.
	ChoiceBoth Choice = iota
	// ChoiceCopyOnly copies without saving.
	ChoiceCopyOnly
	// ChoiceSaveOnly saves without copying.
	ChoiceSaveOnly
)

// Logf, when set, records what the overlay does, for a launch that has no
// terminal to print to.
var Logf = func(format string, args ...any) {}

// Options place the overlay over a capture.
type Options struct {
	// Image is the captured screen.
	Image image.Image
	// Source is the part of Image the window shows, in image pixels.
	Source image.Rectangle
	// Place is where the window goes, in screen DIPs.
	Place mygo.Rectangle
	// Hint is the line the overlay shows while the user drags.
	Hint string
	// Windows are the windows on screen, topmost first. A click picks one;
	// where there are none, as Wayland leaves them, a click picks the whole
	// screen.
	Windows []Window
}

// Window is one thing the user can click: a window, or the menu bar and the
// Dock, which are not windows but have rectangles of their own.
type Window struct {
	// Rect is the window in the pixels of Image.
	Rect image.Rectangle
	// App owns the window, e.g. "WeChat".
	App string
	// Round is whether the window has the rounded corners macOS gives its
	// windows, as the menu bar has none.
	Round bool
}

// Pick shows the capture, lets the user drag what to record, and returns
// where that is in the DIPs of the window, which the caller places on the
// screen.
func Pick(o Options) (region.Rect, error) {
	s := newSelector(o, nil)
	s.pickOnly = true
	if err := run(s); err != nil {
		return region.Rect{}, err
	}
	return s.picked, nil
}

// Select runs the selection and the editor over o, and blocks until the user
// finishes or cancels.
// done runs on the main thread before the window closes, so that it may use
// the clipboard; its error is returned.
func Select(o Options, done func(image.Image, Choice) error) error {
	return run(newSelector(o, done))
}

// run opens the window of s and waits until the user finishes or cancels.
func run(s *selector) error {
	o := s.o
	w := mygo.NewWindow(mygo.WindowOptions{
		Title:           locales.AppName(),
		Frameless:       true,
		AlwaysOnTop:     true,
		SkipTaskbar:     true,
		DisableResize:   true,
		DisableMove:     true,
		DisableMinimize: true,
		DisableMaximize: true,
		DisableClose:    true,
		BackgroundColor: "#000000",
		X:               o.Place.X,
		Y:               o.Place.Y,
		Width:           o.Place.Width,
		Height:          o.Place.Height,
		FullScreen:      runtime.GOOS == "linux",
		Content:         ui.View(s.view),
	})
	s.win = w
	Logf("overlay: window %dx%d at %d,%d", o.Place.Width, o.Place.Height, o.Place.X, o.Place.Y)
	w.Show()
	w.Focus()
	coverMenuBar(w)
	if nudge {
		w.SetSize(o.Place.Width, o.Place.Height)
		w.SetPosition(o.Place.X, o.Place.Y)
	}
	if stop := watchEscape(s.escape); stop != nil {
		defer stop()
	}
	select {
	case err := <-s.results:
		return err
	case <-time.After(idleLimit):
		w.Close()
		return ErrCanceled
	}
}

// nudge moves the window again after coverMenuBar has lifted it: macOS keeps
// an ordinary window below the menu bar, and only a window above it stays
// where it was asked to go.
const nudge = runtime.GOOS == "darwin"

// idleLimit ends an overlay that a compositor never lets anyone finish.
const idleLimit = 10 * time.Minute

// maxTrail bounds the points one jump of the pointer adds to a trail.
const maxTrail = 512

// phase is what the overlay waits for.
type phase uint8

const (
	phaseSelect phase = iota
	phaseEdit
)

// selector is the state of one overlay, read by the view on the main thread.
type selector struct {
	o       Options
	bitmap  *ui.Bitmap
	done    func(image.Image, Choice) error
	results chan error
	win     *mygo.Window

	// box is the window's drawing area as the last frame laid it out.
	box region.Rect
	// from and to are the corners of the selection, in the window's DIPs.
	from, to [2]float32
	hasFrom  bool
	// at is where the pointer is, and hasAt whether it is over the window.
	at    [2]float32
	hasAt bool
	// pressed is whether the pointer went down and did not come back up,
	// onButton whether it went down on the toolbar.
	pressed   bool
	onButton  bool
	pressedOn ui.Rect
	// barDragging is whether the pointer moves the toolbar, and barShift how
	// far the user moved it from where the selection put it.
	barDragging bool
	barShift    [2]float32
	lastAt      [2]float32

	// hover is the button the pointer rests on, and hoverAt when it got there.
	hover   ui.Rect
	hoverAt time.Time

	phase  phase
	crop   image.Image
	mosaic *editor.Mosaic
	board  editor.Board
	tool   editor.Kind
	color  style.Color
	width  float32
	bar    editor.Bar
	// shift is whether Shift was held as the frame read the pointer: a
	// mosaic drag paints along it, and one that holds Shift covers a region.
	shift bool
	// emoji is the emoji the panel left, picker the panel itself, which
	// shows while pickerOpen does, and onPicker whether the press went down
	// on it.
	emoji      string
	picker     editor.Bar
	pickerOpen bool
	onPicker   bool
	// resizingEmoji is whether the pointer drags a corner of the emoji it
	// picked, which stays at the corner of emojiFixed, in the pixels of the
	// capture.
	resizingEmoji bool
	emojiFixed    image.Point

	// round is the corner radius, in DIPs, of the window the selection came
	// from, 0 for a selection the user dragged.
	round float64
	// cropAt is where the crop came from, in the pixels of the capture, and
	// resizing which edges of the selection the pointer drags.
	cropAt   image.Rectangle
	resizing edges

	drafting bool
	draft    editor.Shape

	typing bool
	textAt image.Point
	text   string
	// typingSig is what the field the text is typed into shows, and textSig
	// what it holds: the overlay is made once, so typing opens the field by
	// a signal the tree follows.
	typingSig *ui.Signal[bool]
	textSig   *ui.Signal[string]
	// edited is the text a double click took off the board to type again,
	// nil for a text that is new.
	edited *editor.Shape
	// cropping is whether the pointer drags a new crop, from cropFrom to
	// cropTo, in the window's DIPs.
	cropping bool
	cropFrom ui.Point
	cropTo   ui.Point
	// selected is the text the pointer picked, -1 for none, and moving
	// whether the pointer drags it. moveFrom is where the drag began, and
	// moveShape the text as it was before it.
	selected  int
	moving    bool
	moveFrom  ui.Point
	moveShape editor.Shape

	finished bool
	// escapedAt is when Escape last left something, which a press that comes
	// twice at once is told by.
	escapedAt time.Time
	// pickOnly is whether the drag picks what a recording films rather than
	// a capture to edit, and picked is what it picked, in the DIPs of the
	// window.
	pickOnly bool
	picked   region.Rect
	// el is the canvas the overlay paints on, which repaints as the state
	// it draws from changes.
	el ui.Element
	// barTemplate is the toolbar's buttons, laid out for the window width
	// and the editor state, and barKey where that template was last placed.
	// A pointer move only places it again, or reuses even that, so it does
	// not format the tips or build the buttons.
	barTemplate     editor.Bar
	barTemplateKey  barTemplateKey
	barTemplateLaid bool
	barKey          barLayoutKey
	barLaid         bool
	pickerKey       pickerLayoutKey
	pickerLaid      bool
}

// barTemplateKey is what the toolbar's buttons follow: the window width and
// what the toolbar shows.
type barTemplateKey struct {
	winWidth float32
	tool     editor.Kind
	color    style.Color
	width    float32
	canUndo  bool
	canRedo  bool
	locale   string
}

// barLayoutKey is where the toolbar was placed: the selection, the window
// and how far the user moved it.
type barLayoutKey struct {
	sel, win ui.Rect
	shift    [2]float32
}

// pickerLayoutKey is what the panel's layout follows: the toolbar it
// stands on, the window, and the emoji it marks chosen.
type pickerLayoutKey struct {
	bar, win ui.Rect
	emoji    string
}

// asRGBA returns img as the premultiplied RGBA whose pixels mygo shows as
// they are: it copies any other image, so the capture goes as one, and the
// window and the app share its pixels instead of holding one copy each.
func asRGBA(img image.Image) image.Image {
	if rgba, ok := img.(*image.RGBA); ok && rgba.Bounds().Min == (image.Point{}) && rgba.Stride == 4*rgba.Bounds().Dx() {
		return rgba
	}
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Bounds(), img, b.Min, draw.Src)
	return out
}

func newSelector(o Options, done func(image.Image, Choice) error) *selector {
	if o.Image != nil {
		o.Image = asRGBA(o.Image)
	}
	return &selector{
		o:         o,
		bitmap:    ui.NewBitmap(o.Image),
		done:      done,
		results:   make(chan error, 1),
		tool:      editor.KindRect,
		color:     editor.Colors()[0],
		width:     editor.Widths()[0],
		selected:  -1,
		typingSig: ui.NewSignal(false),
		textSig:   ui.NewSignal(""),
	}
}

// view makes the overlay: it runs once, so the canvas paints itself again as
// the state it draws from changes, and the pointer and the keys reach the
// selector through the handlers.
func (s *selector) view() {
	root := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Ref(&s.el)
	root.Draw(func(p *ui.Painter, r ui.Rect) {
		if s.finished {
			return
		}
		s.box = region.Rect{X: float64(r.X), Y: float64(r.Y), W: float64(r.W), H: float64(r.H)}
		if s.phase == phaseSelect {
			s.paintSelect(p, r)
		} else {
			s.paintEdit(p, r)
		}
	})
	root.OnPointer(s.pointer)
	root.OnPointerMove(s.moved)
	root.OnHover(s.hovered)
	ui.Shortcut(0, ui.KeyEscape, s.escape)
	ui.Shortcut(ui.Cmd, ui.KeyZ, func() {
		if s.editing() {
			s.board.Undo()
			s.repaint()
		}
	})
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyZ, func() {
		if s.editing() {
			s.board.Redo()
			s.repaint()
		}
	})
	ui.Shortcut(0, ui.KeyEnter, func() {
		if s.editing() {
			s.commit(ChoiceCopyOnly)
		}
	})
	// The field a text is typed into is the one part of the overlay that
	// comes and goes, so it follows the signal of what is being typed.
	ui.DynamicOn(s.typingSig.Get, func(bool) {
		if s.phase == phaseEdit && s.typing {
			s.textField()
		}
	})
}

// editing reports whether a key may change the board: in the editor, with no
// text being typed, and with the overlay still open.
func (s *selector) editing() bool {
	return !s.finished && s.phase == phaseEdit && !s.typing
}

// repaint paints the canvas again in the next frame, as the state it draws
// from changed.
func (s *selector) repaint() {
	s.el.Repaint()
}

// pointer reads what the pointer did to the window: the press, the moves of
// a drag, and the release that settles what the press began.
func (s *selector) pointer(ev ui.PointerEvent) {
	if s.finished {
		return
	}
	pt := ui.Point{X: ev.X, Y: ev.Y}
	s.at, s.hasAt = [2]float32{ev.X, ev.Y}, true
	// A mosaic drag covers a region while Shift is held.
	s.shift = ev.Mods&ui.Shift != 0
	switch ev.Kind {
	case ui.PointerPress:
		s.press(ev, pt)
	case ui.PointerMove:
		if !s.windowBox().Contains(pt) {
			// A pointer that leaves the window ends the drag where it goes:
			// no move comes back to it until the press is let go.
			s.release(pt)
			break
		}
		s.drag(pt)
	case ui.PointerRelease, ui.PointerCancel:
		s.release(pt)
	}
	s.repaint()
}

// moved follows the pointer over the window, which the tips, the crosshair
// and the window under it follow.
func (s *selector) moved(x, y float32) {
	if s.finished {
		return
	}
	s.at, s.hasAt = [2]float32{x, y}, true
	s.repaint()
}

// hovered takes the pointer leaving the window.
func (s *selector) hovered(in bool) {
	if s.finished {
		return
	}
	s.hasAt = in
	s.repaint()
}

// press reads the press of a button: the secondary one leaves the capture,
// one that settles a text does that alone, and the rest starts what the
// phase lets the pointer draw.
func (s *selector) press(ev ui.PointerEvent, pt ui.Point) {
	if ev.Button == 1 {
		s.finish(nil, ChoiceBoth, ErrCanceled)
		return
	}
	if s.typing {
		// A press anywhere else settles the text, as Enter does.
		s.commitText()
		return
	}
	if s.phase == phaseSelect {
		s.pressSelect(pt)
		return
	}
	if ev.Clicks == 2 && s.doubleClick(pt) {
		return
	}
	s.pressEdit(pt)
}

// drag follows the pointer of a press, wherever it went.
func (s *selector) drag(pt ui.Point) {
	if s.phase == phaseSelect {
		if s.hasFrom {
			s.to = [2]float32{pt.X, pt.Y}
		}
		return
	}
	if !s.pressed {
		return
	}
	switch {
	case s.barDragging:
		s.barShift[0] += pt.X - s.lastAt[0]
		s.barShift[1] += pt.Y - s.lastAt[1]
		s.lastAt = [2]float32{pt.X, pt.Y}
	case s.resizing != 0:
		s.resizeTo(pt)
	case s.cropping:
		s.cropTo = pt
	case s.resizingEmoji:
		s.resizeEmoji(pt)
	case s.moving:
		s.movePicked(pt)
	case s.drafting:
		s.extendShape(pt)
	}
}

// release settles what the press began.
func (s *selector) release(pt ui.Point) {
	if s.phase == phaseSelect {
		s.releaseSelect(pt)
		return
	}
	if !s.pressed {
		return
	}
	s.pressed = false
	s.barDragging = false
	switch {
	case s.onPicker:
		s.onPicker = false
		if button, ok := s.picker.Hit(pt); ok && button.Rect == s.pressedOn {
			s.act(button.Action)
		}
	case s.resizing != 0:
		s.resizing = 0
		s.rebuild()
	case s.cropping:
		s.cropping = false
		s.applyCrop()
	case s.resizingEmoji:
		s.resizingEmoji = false
	case s.moving:
		s.moving = false
	case s.onButton:
		s.onButton = false
		if button, ok := s.bar.Hit(pt); ok && button.Rect == s.pressedOn {
			s.act(button.Action)
		}
	default:
		s.commitShape()
	}
}

// pressEdit takes the press in the editor: on a button, on the bar itself,
// which it moves, on a side of the selection, which it resizes, or inside it,
// where the tool draws.
func (s *selector) pressEdit(pt ui.Point) {
	s.pressed = true
	s.onButton, s.onPicker = false, false
	if s.pickerOpen && s.picker.Holds(pt) {
		if button, ok := s.picker.Hit(pt); ok {
			s.onPicker = true
			s.pressedOn = button.Rect
		}
		return
	}
	if button, ok := s.bar.Hit(pt); ok && !button.Disabled {
		s.onButton = true
		s.pressedOn = button.Rect
		return
	}
	// A press anywhere else puts the panel of emoji away.
	s.pickerOpen = false
	if s.bar.Holds(pt) {
		s.barDragging = true
		s.lastAt = [2]float32{pt.X, pt.Y}
		return
	}
	if s.tool == editor.KindCrop {
		s.cropping, s.cropFrom, s.cropTo = true, pt, pt
		return
	}
	if e, ok := s.edgeAt(pt); ok {
		s.resizing = e
		return
	}
	if s.selection().Contains(pt) {
		s.beginShape(pt)
	}
}

// doubleClick types a text again, or ends the capture, and reports whether it
// took the press: on the toolbar, or on the panel of emoji it opened, a double
// click is two presses of a button.
func (s *selector) doubleClick(pt ui.Point) bool {
	if s.bar.Holds(pt) || s.picker.Holds(pt) {
		return false
	}
	if i, ok := s.textUnder(pt); ok {
		s.editText(i)
		return true
	}
	s.commit(ChoiceCopyOnly)
	return true
}

// escape settles a text, puts the panel of emoji away, or leaves the capture,
// as a press of Escape does, wherever the press came from.
func (s *selector) escape() {
	if s.finished {
		return
	}
	// The key and the global shortcut that takes it while the window has no
	// keys may both arrive for one press.
	if time.Since(s.escapedAt) < 150*time.Millisecond {
		return
	}
	s.escapedAt = time.Now()
	Logf("overlay: escape phase=%v typing=%v picker=%v", s.phase, s.typing, s.pickerOpen)
	if s.typing {
		// The text an escape leaves was there before, and stays.
		if s.edited != nil {
			s.board.Add(*s.edited)
		}
		s.setTyping(false)
		s.setText("")
		s.edited = nil
		s.repaint()
		return
	}
	if s.pickerOpen {
		// The panel of emoji goes first, and a second Escape leaves.
		s.pickerOpen = false
		s.repaint()
		return
	}
	s.finish(nil, ChoiceBoth, ErrCanceled)
}

// pressSelect starts the drag that picks the part to keep.
func (s *selector) pressSelect(pt ui.Point) {
	s.from, s.to = [2]float32{pt.X, pt.Y}, [2]float32{pt.X, pt.Y}
	s.hasFrom = true
}

// releaseSelect keeps the part the drag picked, and hands it to the editor.
func (s *selector) releaseSelect(pt ui.Point) {
	if !s.hasFrom {
		return
	}
	if !s.draggedFar(pt.X, pt.Y) {
		s.pick(pt)
	}
	if s.cropRect().Empty() {
		s.finish(nil, ChoiceBoth, ErrCanceled)
		return
	}
	if s.pickOnly {
		// The drag is all of it: what it picked is what the caller
		// records, and no tool comes over it.
		s.picked = s.rawSelection()
		s.finish(nil, ChoiceBoth, nil)
		return
	}
	s.startEditing()
}

// pickUp selects the shape at index, which the drag beginning at pt moves.
func (s *selector) pickUp(index int, pt ui.Point) {
	shapes := s.board.Shapes()
	if index < 0 || index >= len(shapes) {
		return
	}
	s.selected = index
	s.moving = true
	s.moveFrom = pt
	s.moveShape = shapes[index]
}

// movePicked moves the shape the pointer picked along with it, kept inside
// the capture.
func (s *selector) movePicked(pt ui.Point) {
	if !s.moving || s.selected < 0 || len(s.moveShape.Pts) == 0 {
		return
	}
	k := s.scale()
	dx := int((pt.X - s.moveFrom.X) * k)
	dy := int((pt.Y - s.moveFrom.Y) * k)
	moved := s.moveShape
	moved.Pts = slices.Clone(s.moveShape.Pts)
	moved.Pts[0] = s.clampAt(image.Pt(
		s.moveShape.Pts[0].X+dx,
		s.moveShape.Pts[0].Y+dy,
	))
	s.board.Replace(s.selected, moved)
}

// act runs what a button of the toolbar does.
func (s *selector) act(a editor.Action) {
	switch a.Kind {
	case editor.ActionTool:
		// The emoji tool's button opens its panel, and a second press puts
		// it away, as the panel's own emoji would.
		again := s.tool == a.Tool && s.pickerOpen
		s.tool = a.Tool
		s.pickerOpen = a.Tool == editor.KindEmoji && !again
		s.selected = -1
	case editor.ActionColor:
		s.color = a.Color
	case editor.ActionWidth:
		s.width = a.Width
	case editor.ActionEmoji:
		s.emoji, s.pickerOpen = a.Emoji, false
		s.placeEmoji(a.Emoji)
	case editor.ActionCommand:
		s.command(a.Command)
	}
}

// command runs one of the toolbar's commands.
func (s *selector) command(cmd editor.Command) {
	switch cmd {
	case editor.CommandUndo:
		s.board.Undo()
		s.selected = -1
	case editor.CommandRedo:
		s.board.Redo()
		s.selected = -1
	case editor.CommandCancel:
		s.finish(nil, ChoiceBoth, ErrCanceled)
	case editor.CommandSave:
		s.commit(ChoiceSaveOnly)
	case editor.CommandCopy:
		s.commit(ChoiceCopyOnly)
	}
}

// startEditing crops what the drag picked and hands it to the editor.
func (s *selector) startEditing() {
	r := s.cropRect()
	img := cropImage(s.o.Image, r)
	if sel := s.selection(); s.round > 0 && sel.W > 0 {
		roundCrop(img, s.round*float64(r.Dx())/float64(sel.W))
	}
	s.cropAt = r
	s.crop = img
	s.mosaic = editor.NewMosaic(img)
	s.phase = phaseEdit
}

// edges says which sides of the selection a drag moves.
type edges uint8

const (
	edgeLeft edges = 1 << iota
	edgeRight
	edgeTop
	edgeBottom
)

// grab is how close to a side of the selection the pointer resizes it.
const grab = 8

// minSelection is the smallest selection the pointer may drag out, in DIPs.
const minSelection = 8

// minEmoji is the smallest emoji the pointer may drag out, in pixels of the
// capture.
const minEmoji = 12

// edgeAt returns the sides of the selection that p is close enough to move.
func (s *selector) edgeAt(p ui.Point) (e edges, ok bool) {
	sel := s.selection()
	if sel.W <= 0 {
		return 0, false
	}
	near := func(v, side float32) bool { return v >= side-grab && v <= side+grab }
	x0, y0 := sel.X, sel.Y
	x1, y1 := sel.X+sel.W, sel.Y+sel.H
	switch {
	case near(p.X, x0) && p.Y >= y0-grab && p.Y <= y1+grab:
		e |= edgeLeft
	case near(p.X, x1) && p.Y >= y0-grab && p.Y <= y1+grab:
		e |= edgeRight
	}
	switch {
	case near(p.Y, y0) && p.X >= x0-grab && p.X <= x1+grab:
		e |= edgeTop
	case near(p.Y, y1) && p.X >= x0-grab && p.X <= x1+grab:
		e |= edgeBottom
	}
	return e, e != 0
}

// resizeTo moves the sides of the selection that the pointer drags to p.
func (s *selector) resizeTo(p ui.Point) {
	r := s.rawSelection()
	x0, y0, x1, y1 := r.X, r.Y, r.X+r.W, r.Y+r.H
	if s.resizing&edgeLeft != 0 {
		x0 = min(float64(p.X), x1-minSelection)
	}
	if s.resizing&edgeRight != 0 {
		x1 = max(float64(p.X), x0+minSelection)
	}
	if s.resizing&edgeTop != 0 {
		y0 = min(float64(p.Y), y1-minSelection)
	}
	if s.resizing&edgeBottom != 0 {
		y1 = max(float64(p.Y), y0+minSelection)
	}
	box := s.windowBox()
	x0, x1 = max(x0, float64(box.X)), min(x1, float64(box.X+box.W))
	y0, y1 = max(y0, float64(box.Y)), min(y1, float64(box.Y+box.H))
	s.from, s.to = [2]float32{float32(x0), float32(y0)}, [2]float32{float32(x1), float32(y1)}
	s.round = 0
}

// rebuild crops the selection again after the pointer resized it, keeping
// the annotations where they are on the capture.
func (s *selector) rebuild() {
	at := s.cropRect()
	if at == s.cropAt || at.Empty() {
		return
	}
	s.board.Shift(s.cropAt.Min.X-at.Min.X, s.cropAt.Min.Y-at.Min.Y)
	s.cropAt = at
	img := cropImage(s.o.Image, at)
	// What the new crop leaves out goes with it.
	s.board.Keep(img.Bounds())
	s.crop = img
	s.mosaic = editor.NewMosaic(img)
}

// draggedFar reports whether the drag the pointer made is worth more than a
// click.
func (s *selector) draggedFar(x, y float32) bool {
	return max(x-s.from[0], s.from[0]-x) > 3 || max(y-s.from[1], s.from[1]-y) > 3
}

// pick takes the window at p, or the whole screen where there is none.
func (s *selector) pick(p ui.Point) {
	box := s.windowBox()
	s.from, s.to = [2]float32{box.X, box.Y}, [2]float32{box.X + box.W, box.Y + box.H}
	s.round = 0
	if window, ok := s.windowAt(p); ok {
		r := s.sourceToWindow(window.Rect)
		s.from, s.to = [2]float32{r.X, r.Y}, [2]float32{r.X + r.W, r.Y + r.H}
		if window.Round {
			s.round = windowRadius
		}
	}
}

// windowAt returns the topmost window under p of the window's DIPs, in the
// pixels of the capture.
func (s *selector) windowAt(p ui.Point) (Window, bool) {
	at := s.toSource(p)
	for _, window := range s.o.Windows {
		if at.In(window.Rect) {
			return window, true
		}
	}
	return Window{}, false
}

// toSource returns where p of the window falls in the capture the window
// shows.
func (s *selector) toSource(p ui.Point) image.Point {
	box := s.windowBox()
	if box.W <= 0 || s.o.Source.Empty() {
		return image.Point{}
	}
	k := float64(s.o.Source.Dx()) / float64(box.W)
	return image.Pt(
		s.o.Source.Min.X+int((float64(p.X)-float64(box.X))*k),
		s.o.Source.Min.Y+int((float64(p.Y)-float64(box.Y))*k),
	)
}

// sourceToWindow returns r of the capture in the window's DIPs.
func (s *selector) sourceToWindow(r image.Rectangle) ui.Rect {
	box := s.windowBox()
	k := box.W / float32(max(s.o.Source.Dx(), 1))
	return ui.Rect{
		X: box.X + float32(r.Min.X-s.o.Source.Min.X)*k,
		Y: box.Y + float32(r.Min.Y-s.o.Source.Min.Y)*k,
		W: float32(r.Dx()) * k,
		H: float32(r.Dy()) * k,
	}
}

// beginShape starts what the tool draws at pt, which is in the window's DIPs.
func (s *selector) beginShape(pt ui.Point) {
	at := s.toCapture(pt)
	if s.tool == editor.KindText {
		// A text that is already there is picked by the click, and the drag
		// that may follow moves it, rather than a second one being written
		// over it.
		if i, ok := s.textUnder(pt); ok {
			s.pickUp(i, pt)
			return
		}
		s.selected = -1
		s.edited = nil
		s.textAt = at
		s.setText("")
		s.setTyping(true)
		s.pressed = false
		return
	}
	if s.tool == editor.KindBadge {
		// A badge is placed rather than dragged, and numbers what came
		// before it. The press stays on, so that the pointer going down
		// again next frame does not place a second one.
		s.board.Add(editor.Shape{
			Kind:  editor.KindBadge,
			Color: s.color,
			Width: s.width * 12,
			Pts:   []image.Point{at},
			Text:  strconv.Itoa(s.board.NextBadge()),
		})
		return
	}
	if s.tool == editor.KindEmoji {
		// A drag of a corner of the emoji picked resizes it, a drag of the
		// emoji itself moves it, and a click anywhere else leaves both.
		if s.selected >= 0 {
			if fixed, ok := s.emojiCorner(pt, s.selected); ok {
				s.resizingEmoji, s.emojiFixed = true, fixed
				return
			}
		}
		if i, ok := s.emojiUnder(pt); ok {
			s.pickUp(i, pt)
			return
		}
		s.selected = -1
		return
	}
	s.drafting = true
	s.draft = editor.Shape{
		Kind:  s.tool,
		Color: s.color,
		Pts:   []image.Point{at, at},
	}
	switch {
	case s.tool != editor.KindMosaic:
		s.draft.Width = s.width * s.scale()
	case !s.shift:
		// A mosaic paints along the pointer, wider than a stroke of the
		// width the toolbar shows, and covers the box a drag spans while
		// Shift is held.
		s.draft.Kind = editor.KindMosaicBrush
		s.draft.Width = s.width * s.scale() * 4
	}
}

// extendShape keeps what the tool draws up with the pointer.
func (s *selector) extendShape(pt ui.Point) {
	if !s.drafting || len(s.draft.Pts) == 0 {
		return
	}
	at := s.toCapture(pt)
	switch s.draft.Kind {
	case editor.KindPen, editor.KindMosaicBrush:
		last := s.draft.Pts[len(s.draft.Pts)-1]
		dx, dy := at.X-last.X, at.Y-last.Y
		if max(dx, -dx) < 2 && max(dy, -dy) < 2 {
			return
		}
		// A pointer that jumps leaves a trail: fill the gap a step at a time.
		step := max(s.draft.Width/2, 2)
		gap := int(math.Hypot(float64(dx), float64(dy)) / float64(step))
		for i := 1; i <= min(gap, maxTrail); i++ {
			t := float64(i) / float64(gap+1)
			s.draft.Pts = append(s.draft.Pts, image.Pt(
				last.X+int(float64(dx)*t),
				last.Y+int(float64(dy)*t),
			))
		}
		s.draft.Pts = append(s.draft.Pts, at)
	default:
		s.draft.Pts[1] = at
	}
}

// commitShape puts the shape being drawn on the board.
func (s *selector) commitShape() {
	if !s.drafting {
		return
	}
	s.board.Add(s.draft)
	s.selected = -1
	s.drafting = false
	s.draft = editor.Shape{}
}

// commitText puts the text the user typed on the board.
func (s *selector) commitText() {
	if s.text != "" {
		width := s.width * 12
		if s.edited != nil {
			// The text keeps the size it was typed at.
			width = s.edited.Width
		}
		s.board.Add(editor.Shape{
			Kind:  editor.KindText,
			Color: s.color,
			Width: width,
			Pts:   []image.Point{s.textAt},
			Text:  s.text,
		})
	}
	s.setTyping(false)
	s.setText("")
	s.edited, s.selected = nil, -1
}

// commit renders the capture with its annotations and finishes.
func (s *selector) commit(choice Choice) {
	if s.phase != phaseEdit || s.crop == nil {
		s.finish(nil, choice, ErrCanceled)
		return
	}
	s.commitShape()
	s.finish(editor.Render(s.crop, &s.board, s.mosaic), choice, nil)
}

// finish reports the outcome and closes the window.
func (s *selector) finish(img image.Image, choice Choice, err error) {
	if s.finished {
		return
	}
	Logf("overlay: finish choice=%v err=%v phase=%v", choice, err, s.phase)
	s.finished = true
	if err == nil && img != nil && s.done != nil {
		err = s.done(img, choice)
	}
	s.results <- err
	if s.win != nil {
		s.win.Close()
		s.win = nil
	}
	// The capture and its frames are large, and spent: the app that stays
	// for the next one should not keep them.
	s.o.Image = nil
	s.bitmap = nil
	s.crop = nil
	s.mosaic = nil
	s.done = nil
}

// textField types a text over the capture. The field has a look of its own
// rather than the theme's: it stands over the capture, which it keeps visible
// through a background that shows what the text is about to cover.
func (s *selector) textField() {
	x, y := s.toWindow(s.textAt)
	size := s.textSize()
	const width = 240
	ui.Overlay(func() {
		field := ui.TextInputBase(s.textSig)
		field.Style(
			style.Position(style.Absolute), style.Left(x-6), style.Top(y-size*0.2), style.Width(width),
			style.Padding(size*0.18, 7), style.Radius(6), style.FontSize(size),
			style.Background(style.RGBA(18, 18, 22, 0.42)),
			style.BorderWidth(1), style.BorderColor(style.RGBA(255, 255, 255, 0.18)),
			style.TextColor(style.RGB(255, 255, 255)),
		).AutoFocus()
		field.OnChange(func() { s.text = s.textSig.Get() })
		field.OnSubmit(func() { s.settleText() })
		// A press anywhere else settles the text, as Enter does.
		field.OnPressOutside(func() { s.settleText() })
	})
}

// settleText puts the text the field holds on the board, and repaints the
// canvas its outline was taken out of.
func (s *selector) settleText() {
	s.commitText()
	s.repaint()
}

// setTyping opens or closes the field a text is typed into, which the tree
// follows by a signal.
func (s *selector) setTyping(on bool) {
	s.typing = on
	s.typingSig.Set(on)
}

// setText puts text in the field, and in what the selector reads of it.
func (s *selector) setText(text string) {
	s.text = text
	s.textSig.Set(text)
}

// sign returns 1 for a point to the right or below where it started, and -1
// for the rest.
func sign(n int) int {
	if n < 0 {
		return -1
	}
	return 1
}

// clampAt keeps the corner, or the point, of what the pointer drags inside
// the capture.
func (s *selector) clampAt(at image.Point) image.Point {
	bounds := s.crop.Bounds()
	at.X = min(max(at.X, 0), bounds.Dx())
	at.Y = min(max(at.Y, 0), bounds.Dy())
	return at
}

// textSize returns the height of the glyphs of the text being typed, in the
// window's DIPs: the one the text had, or the one the toolbar gives.
func (s *selector) textSize() float32 {
	width := s.width * 12
	if s.edited != nil {
		width = s.edited.Width
	}
	return width / s.scale()
}

// textUnder returns the index of the text under p, in the window's DIPs.
func (s *selector) textUnder(p ui.Point) (int, bool) {
	return s.shapeUnder(p, editor.KindText)
}

// emojiUnder returns the index of the emoji under p, in the window's DIPs.
func (s *selector) emojiUnder(p ui.Point) (int, bool) {
	return s.shapeUnder(p, editor.KindEmoji)
}

// emojiSize is the size the emoji tool places at first, in DIPs, whatever the
// capture: the same emoji reads as the same size everywhere.
const emojiSize = 40

// placeEmoji puts emoji in the middle of the selection, picked, where a drag
// moves it and a drag of a corner resizes it.
func (s *selector) placeEmoji(emoji string) {
	sel := s.selection()
	if emoji == "" || sel.W <= 0 || s.crop == nil {
		return
	}
	// Small enough for the capture to hold it, which a tiny selection is not.
	size := min(emojiSize, min(sel.W, sel.H))
	s.board.Add(editor.Shape{
		Kind:  editor.KindEmoji,
		Width: size * s.scale(),
		Pts:   []image.Point{s.toCapture(ui.Point{X: sel.X + sel.W/2, Y: sel.Y + sel.H/2})},
		Text:  emoji,
	})
	s.selected = s.board.Len() - 1
}

// emojiCorner returns the corner of the emoji at index opposite to p, in the
// pixels of the capture, for a drag to resize it by, and reports whether p is
// on a corner of it.
func (s *selector) emojiCorner(p ui.Point, index int) (image.Point, bool) {
	shapes := s.board.Shapes()
	if index < 0 || index >= len(shapes) || shapes[index].Kind != editor.KindEmoji {
		return image.Point{}, false
	}
	box := s.pickedBox(shapes[index])
	for _, corner := range [4][2]float32{
		{box.X, box.Y}, {box.X + box.W, box.Y},
		{box.X, box.Y + box.H}, {box.X + box.W, box.Y + box.H},
	} {
		if max(corner[0]-p.X, p.X-corner[0]) > grab || max(corner[1]-p.Y, p.Y-corner[1]) > grab {
			continue
		}
		return s.toCapture(ui.Point{
			X: box.X + (box.X + box.W - corner[0]),
			Y: box.Y + (box.Y + box.H - corner[1]),
		}), true
	}
	return image.Point{}, false
}

// resizeEmoji sizes the emoji the pointer picked by the corner it drags, which
// stays the square its glyph is, around the corner that does not move.
func (s *selector) resizeEmoji(pt ui.Point) {
	shapes := s.board.Shapes()
	if s.selected < 0 || s.selected >= len(shapes) {
		return
	}
	emoji := shapes[s.selected]
	at := s.toCapture(pt)
	dx, dy := at.X-s.emojiFixed.X, at.Y-s.emojiFixed.Y
	size := float32(max(max(dx, -dx), int(float64(max(dy, -dy))/1.15)))
	size = max(size, minEmoji)
	emoji.Width = size
	emoji.Pts = []image.Point{{
		X: s.emojiFixed.X + sign(dx)*int(size/2),
		Y: s.emojiFixed.Y + sign(dy)*int(size*1.15/2),
	}}
	s.board.Replace(s.selected, emoji)
}

// shapeUnder returns the index of the shape of kind k under p, in the
// window's DIPs.
func (s *selector) shapeUnder(p ui.Point, k editor.Kind) (int, bool) {
	for i, shape := range s.board.Shapes() {
		if shape.Kind != k || shape.Text == "" {
			continue
		}
		if s.pickedBox(shape).Contains(p) {
			return i, true
		}
	}
	return 0, false
}

// pickedBox returns where a text or an emoji shows in the window: a text
// from its corner, and an emoji around the point it sits on.
func (s *selector) pickedBox(shape editor.Shape) ui.Rect {
	if len(shape.Pts) == 0 {
		return ui.Rect{}
	}
	w, h := editor.Extent(shape)
	x, y := s.toWindow(shape.Pts[0])
	k := s.scale()
	box := ui.Rect{X: x, Y: y, W: w / k, H: h / k}
	if shape.Kind == editor.KindEmoji {
		box.X -= box.W / 2
		box.Y -= box.H / 2
	}
	return box
}

// editText takes the text at index off the board and types it again, at the
// size and in the color it was written.
func (s *selector) editText(index int) {
	shape, ok := s.board.Take(index)
	if !ok || shape.Kind != editor.KindText {
		return
	}
	s.edited = &shape
	s.selected = -1
	s.moving = false
	s.setText(shape.Text)
	s.setTyping(true)
	s.textAt = shape.Pts[0]
	s.color = shape.Color
}

// paintSelect draws the capture, dims what is not selected, and labels the
// selection with the size it has in pixels.
func (s *selector) paintSelect(p *ui.Painter, r ui.Rect) {
	p.ImageRegion(s.bitmap, s.sourceRect(), r, ui.ImageOptions{})
	dim := style.RGBA(0, 0, 0, 0.45)
	sel, selected := s.dragged()
	if !selected {
		if s.paintWindowHover(p, r, dim) {
			return
		}
		p.Fill(r, dim, 0)
		s.paintCrosshair(p)
		s.paintHint(p, r)
		return
	}
	s.dimOutside(p, r, sel, 0, dim)
	p.Border(sel, style.RGB(52, 199, 89), 2.5, 0)
	s.paintSize(p, sel)
	s.paintHint(p, r)
}

// paintEdit draws the capture, its annotations and the toolbar.
func (s *selector) paintEdit(p *ui.Painter, r ui.Rect) {
	sel := s.selection()
	p.ImageRegion(s.bitmap, s.sourceRect(), r, ui.ImageOptions{})
	if s.cropping {
		// The drag picks what is left of the capture, so it is what stays lit.
		draft := s.cropDraft()
		s.dimOutside(p, r, draft, 0, style.RGBA(0, 0, 0, 0.55))
		p.Border(draft, style.RGB(52, 199, 89), 2, 0)
	} else {
		s.dimOutside(p, r, sel, float32(s.round), style.RGBA(0, 0, 0, 0.45))
	}

	shapes := slices.Clone(s.board.Shapes())
	if s.drafting {
		shapes = append(shapes, s.draft)
	}
	editor.Paint(p, shapes, s.mosaic, 1/s.scale(), sel)
	s.paintMosaicGuide(p)
	if !s.cropping {
		p.Border(sel, style.RGB(52, 199, 89), 2.5, float32(s.round))
		s.paintHandles(p, sel)
		s.paintGrab(p, sel)
	}
	s.paintPicked(p)

	s.layoutBar(sel, r)
	s.bar.Draw(p, ui.Point{X: s.at[0], Y: s.at[1]}, s.hasAt)
	if s.pickerOpen {
		// The panel stands on the toolbar, which the user may have moved.
		s.layoutPicker(r)
		s.picker.Draw(p, ui.Point{X: s.at[0], Y: s.at[1]}, s.hasAt)
	}
	s.paintTip(p, r)
}

// layoutBar places the toolbar for sel in win. Its buttons are laid out
// again only when the window width or what they show changes, and they are
// placed again only when the selection or the user's shift moves them: a
// drag across the capture costs neither, and a resize costs a copy.
func (s *selector) layoutBar(sel, win ui.Rect) {
	canUndo, canRedo := s.board.Len() > 0, s.board.CanRedo()
	templateKey := barTemplateKey{
		winWidth: win.W,
		tool:     s.tool, color: s.color, width: s.width,
		canUndo: canUndo, canRedo: canRedo,
		locale: ui.Current().Locale(),
	}
	if !s.barTemplateLaid || templateKey != s.barTemplateKey {
		s.barTemplate = editor.LayoutTemplate(win.W, editor.State{
			Tool:    s.tool,
			Color:   s.color,
			Width:   s.width,
			CanUndo: canUndo,
			CanRedo: canRedo,
		})
		s.barTemplateKey = templateKey
		s.barTemplateLaid = true
		s.barLaid = false
	}
	key := barLayoutKey{sel: sel, win: win, shift: s.barShift}
	if s.barLaid && key == s.barKey {
		return
	}
	s.bar = editor.Place(s.barTemplate, sel, win)
	s.placeBar(win)
	// placeBar keeps the toolbar inside the window, which may have moved
	// barShift: the layout follows the shift it settled on.
	key.shift = s.barShift
	s.barKey = key
	s.barLaid = true
}

// layoutPicker places the panel of emoji on the toolbar, and does it again
// only when the toolbar, the window or the chosen emoji changed.
func (s *selector) layoutPicker(win ui.Rect) {
	key := pickerLayoutKey{bar: s.bar.Rect, win: win, emoji: s.emoji}
	if s.pickerLaid && key == s.pickerKey {
		return
	}
	s.picker = editor.LayoutPicker(s.bar, win, s.emoji)
	s.pickerKey = key
	s.pickerLaid = true
}

// paintMosaicGuide frames the mosaic the pointer drags out: the squares hide
// what they cover, so a frame says where a box stops, and a band says where a
// brush went.
func (s *selector) paintMosaicGuide(p *ui.Painter) {
	if !s.drafting || s.mosaic == nil {
		return
	}
	accent := style.RGB(52, 199, 89)
	switch s.draft.Kind {
	case editor.KindMosaic:
		area := s.mosaic.Area(s.draft)
		if area.Empty() {
			return
		}
		x0, y0 := s.toWindow(area.Min)
		x1, y1 := s.toWindow(area.Max)
		p.Border(ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, accent, 1.5, 0)
	case editor.KindMosaicBrush:
		if len(s.draft.Pts) < 2 {
			return
		}
		path := &ui.Path{}
		for i, pt := range s.draft.Pts {
			x, y := s.toWindow(pt)
			if i == 0 {
				path.MoveTo(x, y)
				continue
			}
			path.LineTo(x, y)
		}
		p.StrokePath(path, 2*s.draft.Width/s.scale(), style.RGBA(52, 199, 89, 0.28))
		p.StrokePath(path, 1, style.RGBA(52, 199, 89, 0.8))
	}
}

// paintGrab shows which side of the selection the pointer would move.
func (s *selector) paintGrab(p *ui.Painter, sel ui.Rect) {
	if !s.hasAt || s.pressed || s.bar.Holds(ui.Point{X: s.at[0], Y: s.at[1]}) {
		return
	}
	e, ok := s.edgeAt(ui.Point{X: s.at[0], Y: s.at[1]})
	if !ok {
		return
	}
	const thick = float32(4)
	accent := style.RGB(52, 199, 89)
	if e&edgeLeft != 0 {
		p.Fill(ui.Rect{X: sel.X - thick/2, Y: sel.Y, W: thick, H: sel.H}, accent, thick/2)
	}
	if e&edgeRight != 0 {
		p.Fill(ui.Rect{X: sel.X + sel.W - thick/2, Y: sel.Y, W: thick, H: sel.H}, accent, thick/2)
	}
	if e&edgeTop != 0 {
		p.Fill(ui.Rect{X: sel.X, Y: sel.Y - thick/2, W: sel.W, H: thick}, accent, thick/2)
	}
	if e&edgeBottom != 0 {
		p.Fill(ui.Rect{X: sel.X, Y: sel.Y + sel.H - thick/2, W: sel.W, H: thick}, accent, thick/2)
	}
}

// paintHandles marks the corners of the selection: the pointer drags one to
// resize what was picked, which the grab at an edge does not show until the
// pointer is on it.
func (s *selector) paintHandles(p *ui.Painter, sel ui.Rect) {
	const radius = float32(4.5)
	accent := style.RGB(52, 199, 89)
	for _, corner := range [][2]float32{
		{sel.X, sel.Y},
		{sel.X + sel.W, sel.Y},
		{sel.X, sel.Y + sel.H},
		{sel.X + sel.W, sel.Y + sel.H},
	} {
		p.Fill(ui.Rect{
			X: corner[0] - radius, Y: corner[1] - radius,
			W: 2 * radius, H: 2 * radius,
		}, accent, radius)
	}
}

// placeBar moves the toolbar where the user dragged it, kept inside r.
func (s *selector) placeBar(r ui.Rect) {
	const margin = float32(4)
	loX := r.X + margin - s.bar.Rect.X
	hiX := max(r.X+r.W-margin-s.bar.Rect.W-s.bar.Rect.X, loX)
	loY := r.Y + margin - s.bar.Rect.Y
	hiY := max(r.Y+r.H-margin-s.bar.Rect.H-s.bar.Rect.Y, loY)
	s.barShift[0] = min(max(s.barShift[0], loX), hiX)
	s.barShift[1] = min(max(s.barShift[1], loY), hiY)
	s.bar.Move(s.barShift[0], s.barShift[1])
}

// paintTip names the button the pointer rests on.
func (s *selector) paintTip(p *ui.Painter, r ui.Rect) {
	if !s.hasAt || s.drafting {
		s.hover = ui.Rect{}
		return
	}
	button, ok := s.bar.Hit(ui.Point{X: s.at[0], Y: s.at[1]})
	if !ok || button.Tip == "" {
		s.hover = ui.Rect{}
		return
	}
	if button.Rect != s.hover {
		s.hover, s.hoverAt = button.Rect, p.Now()
	}
	if wait := editor.TipDelay - p.Now().Sub(s.hoverAt); wait > 0 {
		p.RepaintAfter(wait)
		return
	}
	editor.DrawTip(p, button.Rect, button.Tip, r)
}

// dimOutside dims the window around sel, whose corners are rounded by
// radius, and shows what sel keeps as it is.
func (s *selector) dimOutside(p *ui.Painter, r, sel ui.Rect, radius float32, dim style.Color) {
	p.Fill(r, dim, 0)
	p.Clip(sel, radius, func() {
		p.ImageRegion(s.bitmap, s.sourceRect(), r, ui.ImageOptions{})
	})
}

// paintWindowHover marks the window a click would pick, and reports
// whether it drew one.
func (s *selector) paintWindowHover(p *ui.Painter, r ui.Rect, dim style.Color) bool {
	if !s.hasAt || s.hasFrom {
		return false
	}
	window, ok := s.windowAt(ui.Point{X: s.at[0], Y: s.at[1]})
	if !ok {
		return false
	}
	hover := s.sourceToWindow(window.Rect)
	radius := float32(0)
	if window.Round {
		radius = windowRadius
	}
	// What a click would take stays bright; the rest dims.
	s.dimOutside(p, r, hover, radius, dim)
	p.Border(hover, style.RGB(52, 199, 89), 2.5, radius)
	if window.App != "" {
		editor.DrawTip(p, hover, window.App, r)
	}
	return true
}

// paintCrosshair marks where the pointer is, so that the selection starts
// where the eye expects it to.
func (s *selector) paintCrosshair(p *ui.Painter) {
	if !s.hasAt {
		return
	}
	box := s.windowBox()
	line := style.RGBA(255, 255, 255, 0.55)
	p.Line(box.X, s.at[1], box.X+box.W, s.at[1], 1, line)
	p.Line(s.at[0], box.Y, s.at[0], box.Y+box.H, 1, line)
}

// paintSize labels the selection with its size in the capture's pixels.
func (s *selector) paintSize(p *ui.Painter, sel ui.Rect) {
	box := s.windowBox()
	px := region.Mapping{Source: s.o.Source, Dst: s.box}.Pixels(region.Rect{
		X: float64(sel.X), Y: float64(sel.Y), W: float64(sel.W), H: float64(sel.H),
	})
	label := fmt.Sprintf("%d × %d", px.Dx(), px.Dy())
	const size, pad = float32(12), float32(6)
	l := p.ShapeText(label, style.FontSize(size), 0)
	w, h := l.Width, l.Height
	x := min(sel.X+sel.W-w-pad, box.X+box.W-w-pad)
	y := sel.Y + sel.H + pad
	if y+h+2*pad > box.Y+box.H {
		y = sel.Y - h - 2*pad
	}
	p.Fill(ui.Rect{X: x - pad, Y: y, W: w + 2*pad, H: h + 2*pad}, style.RGBA(0, 0, 0, 0.75), 4)
	p.Text(l, x, y+pad, style.RGB(255, 255, 255))
}

// paintHint shows what the pointer does and what the keys mean.
func (s *selector) paintHint(p *ui.Painter, r ui.Rect) {
	hint := s.o.Hint
	if hint == "" {
		hint = locales.Hint()
	}
	const size, pad = float32(11), float32(7)
	l := p.ShapeText(hint, style.FontSize(size), 0)
	w, h := l.Width, l.Height
	x := r.X + (r.W-w)/2
	y := r.Y + 24
	p.Fill(ui.Rect{X: x - pad, Y: y - pad, W: w + 2*pad, H: h + 2*pad}, style.RGBA(0, 0, 0, 0.70), 6)
	p.Text(l, x, y, style.RGB(255, 255, 255))
}

// dragged returns the rectangle being dragged, in the window's DIPs.
func (s *selector) dragged() (ui.Rect, bool) {
	if !s.hasFrom {
		return ui.Rect{}, false
	}
	r := s.rawSelection()
	if r.Empty() {
		return ui.Rect{}, false
	}
	return ui.Rect{X: float32(r.X), Y: float32(r.Y), W: float32(r.W), H: float32(r.H)}, true
}

// selection returns the rectangle the editor works in, in the window's DIPs.
func (s *selector) selection() ui.Rect {
	sel, _ := s.dragged()
	return sel
}

// rawSelection returns the corners dragged, clamped to the window.
func (s *selector) rawSelection() region.Rect {
	if !s.hasFrom {
		return region.Rect{}
	}
	return region.FromCorners(
		float64(s.from[0]), float64(s.from[1]),
		float64(s.to[0]), float64(s.to[1]),
	).ClampTo(s.box)
}

// cropRect returns the part of the capture the selection keeps.
func (s *selector) cropRect() image.Rectangle {
	if !s.hasFrom {
		return image.Rectangle{}
	}
	return region.Mapping{Source: s.o.Source, Dst: s.box}.Pixels(s.rawSelection())
}

// scale returns how many pixels of the capture a DIP of the window holds.
func (s *selector) scale() float32 {
	sel := s.selection()
	if sel.W <= 0 || s.crop == nil {
		return 1
	}
	return float32(s.crop.Bounds().Dx()) / sel.W
}

// toCapture returns where p of the window falls in the capture.
func (s *selector) toCapture(p ui.Point) image.Point {
	sel := s.selection()
	k := s.scale()
	at := image.Pt(
		int((p.X-sel.X)*k),
		int((p.Y-sel.Y)*k),
	)
	if s.crop != nil {
		at.X = min(max(at.X, 0), s.crop.Bounds().Dx())
		at.Y = min(max(at.Y, 0), s.crop.Bounds().Dy())
	}
	return at
}

// toWindow returns where a point of the capture falls in the window.
func (s *selector) toWindow(pt image.Point) (float32, float32) {
	sel := s.selection()
	k := s.scale()
	return sel.X + float32(pt.X)/k, sel.Y + float32(pt.Y)/k
}

// sourceRect returns the part of the bitmap the window shows.
func (s *selector) sourceRect() ui.Rect {
	return ui.Rect{
		X: float32(s.o.Source.Min.X), Y: float32(s.o.Source.Min.Y),
		W: float32(s.o.Source.Dx()), H: float32(s.o.Source.Dy()),
	}
}

// windowBox returns the layout box as a ui.Rect.
func (s *selector) windowBox() ui.Rect {
	return ui.Rect{
		X: float32(s.box.X), Y: float32(s.box.Y),
		W: float32(s.box.W), H: float32(s.box.H),
	}
}

// cropImage returns the part of img inside r.
func cropImage(img image.Image, r image.Rectangle) *image.RGBA {
	r = r.Intersect(img.Bounds())
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(out, out.Bounds(), img, r.Min, draw.Src)
	return out
}

// paintPicked outlines the text the pointer picked, which a drag moves.
func (s *selector) paintPicked(p *ui.Painter) {
	if s.selected < 0 || s.typing {
		return
	}
	shapes := s.board.Shapes()
	if s.selected >= len(shapes) {
		return
	}
	box := s.pickedBox(shapes[s.selected])
	accent := style.RGB(52, 199, 89)
	p.Border(ui.Rect{
		X: box.X - 3, Y: box.Y - 3, W: box.W + 6, H: box.H + 6,
	}, accent, 1.5, 0)
	if shapes[s.selected].Kind != editor.KindEmoji {
		return
	}
	// The corners of an emoji are where a drag resizes it, so they show.
	const radius = float32(3.5)
	for _, corner := range [4][2]float32{
		{box.X, box.Y}, {box.X + box.W, box.Y},
		{box.X, box.Y + box.H}, {box.X + box.W, box.Y + box.H},
	} {
		p.Fill(ui.Rect{
			X: corner[0] - radius, Y: corner[1] - radius,
			W: 2 * radius, H: 2 * radius,
		}, accent, radius)
	}
}

// cropDraft returns the rectangle the pointer drags with the crop tool, in
// the window's DIPs.
func (s *selector) cropDraft() ui.Rect {
	x0, x1 := min(s.cropFrom.X, s.cropTo.X), max(s.cropFrom.X, s.cropTo.X)
	y0, y1 := min(s.cropFrom.Y, s.cropTo.Y), max(s.cropFrom.Y, s.cropTo.Y)
	return ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// applyCrop keeps the part of the capture the crop tool dragged over, and
// leaves the toolbar on a tool that draws.
func (s *selector) applyCrop() {
	draft := s.cropDraft()
	if draft.W < minSelection || draft.H < minSelection {
		return
	}
	box := s.windowBox()
	clampX := func(v float32) float32 { return min(max(v, box.X), box.X+box.W) }
	clampY := func(v float32) float32 { return min(max(v, box.Y), box.Y+box.H) }
	x0, x1 := clampX(draft.X), clampX(draft.X+draft.W)
	y0, y1 := clampY(draft.Y), clampY(draft.Y+draft.H)
	s.from, s.to = [2]float32{float32(x0), float32(y0)}, [2]float32{float32(x1), float32(y1)}
	s.round = 0
	s.rebuild()
	s.tool = editor.KindRect
	s.selected = -1
}
