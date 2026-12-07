package overlay

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/douglarek/kacha/internal/editor"
	"github.com/douglarek/kacha/internal/region"
	"github.com/douglarek/kacha/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// screen draws a stand-in for a captured desktop: a gradient with blocks.
func screen(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{
				R: uint8(40 + x*80/w),
				G: uint8(70 + y*120/h),
				B: 160,
				A: 255,
			})
		}
	}
	draw.Draw(img, image.Rect(80, 80, 380, 240), image.NewUniform(color.RGBA{R: 240, G: 240, B: 245, A: 255}), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(440, 120, 700, 380), image.NewUniform(color.RGBA{R: 250, G: 214, B: 170, A: 255}), image.Point{}, draw.Src)
	// Lines stand in for the text a mosaic hides.
	for y := 240; y < 470; y += 16 {
		draw.Draw(img, image.Rect(240, y, 560, y+7), image.NewUniform(color.RGBA{R: 30, G: 40, B: 60, A: 255}), image.Point{}, draw.Src)
	}
	return img
}

// open returns a selector over a fake desktop, and its tester.
func open(t *testing.T, done func(image.Image, Choice) error) (*selector, *ui.Tester) {
	t.Helper()
	src := screen(1200, 800)
	s := newSelector(Options{
		Image:  src,
		Source: src.Bounds(),
		Place:  mygo.Rectangle{Width: 600, Height: 400},
	}, done)
	return s, ui.NewTester(s.view, 600, 400)
}

// selectArea drags the selection a test edits.
func selectArea(t *testing.T, tt *ui.Tester) {
	t.Helper()
	tt.Press(ui.Point{X: 100, Y: 100}, 0)
	tt.MoveTo(ui.Point{X: 300, Y: 250})
	tt.Release(ui.Point{X: 300, Y: 250})
}

func TestDragStartsEditing(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)

	if s.phase != phaseEdit {
		t.Fatalf("phase = %v, want the editor", s.phase)
	}
	if want := image.Rect(0, 0, 400, 300); s.crop.Bounds() != want {
		t.Errorf("crop = %v, want %v", s.crop.Bounds(), want)
	}
	if s.bar.Rect.W <= 0 {
		t.Error("the toolbar was not laid out")
	}
}

func TestDrawFinishesWithAnImage(t *testing.T) {
	var got image.Image
	var choice Choice
	s, tt := open(t, func(img image.Image, c Choice) error {
		got, choice = img, c
		return nil
	})
	selectArea(t, tt)

	tt.Press(ui.Point{X: 150, Y: 150}, 0)
	tt.MoveTo(ui.Point{X: 220, Y: 200})
	tt.Release(ui.Point{X: 220, Y: 200})
	if s.board.Len() != 1 {
		t.Fatalf("board holds %d shapes, want 1", s.board.Len())
	}

	tt.Key(0, ui.KeyEnter)
	if got == nil {
		t.Fatal("nothing was delivered")
	}
	if want := image.Rect(0, 0, 400, 300); got.Bounds() != want {
		t.Errorf("delivered %v, want %v", got.Bounds(), want)
	}
	if choice != ChoiceCopyOnly {
		t.Errorf("choice = %v, want the clipboard", choice)
	}
	if !hasRed(got) {
		t.Error("the shape is not in the delivered image")
	}
}

// writeText types a text at pt with the text tool, as a click and Enter do.
func writeText(t *testing.T, s *selector, tt *ui.Tester, pt image.Point, text string) {
	t.Helper()
	s.tool = editor.KindText
	tt.ClickAt(ui.Point{X: float32(pt.X), Y: float32(pt.Y)})
	tt.Type(text)
	tt.Key(0, ui.KeyEnter)
	if s.typing {
		t.Fatal("the text is still being typed")
	}
}

func TestDraggingAPickedTextMovesIt(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)
	writeText(t, s, tt, image.Pt(200, 200), "挪我")
	// Longer than the double click window, so that the press picks the text
	// rather than opening it.
	tt.Advance(time.Second)
	before := s.board.Shapes()[0].Pts[0]

	tt.Press(ui.Point{X: 200, Y: 200}, 0)
	if s.selected != 0 {
		t.Fatalf("picked %d, want the text", s.selected)
	}
	tt.MoveTo(ui.Point{X: 240, Y: 230})
	tt.Release(ui.Point{X: 240, Y: 230})

	if s.typing {
		t.Error("dragging the text started another one")
	}
	got := s.board.Shapes()[0].Pts[0]
	if got == before {
		t.Errorf("the text stayed at %v, want it moved", before)
	}
	if got.Y <= before.Y {
		t.Errorf("text moved to %v, want it lower than %v", got, before)
	}
}

func TestDoubleClickingATextTypesItAgain(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)
	writeText(t, s, tt, image.Pt(200, 200), "改这里")
	if s.board.Len() != 1 {
		t.Fatalf("board holds %d shapes, want the text", s.board.Len())
	}

	// 1.0 hands the count of clicks in a row to the press, so a double click
	// is one press that says it is the second: a click picks the text, and
	// the press that follows it opens the text it picked.
	tt.PressButton(ui.Point{X: 200, Y: 200}, 0, 1)
	tt.ReleaseButton(ui.Point{X: 200, Y: 200}, 0)
	if s.selected != 0 {
		t.Fatalf("picked %d, want the text", s.selected)
	}
	tt.PressButton(ui.Point{X: 200, Y: 200}, 0, 2)
	tt.ReleaseButton(ui.Point{X: 200, Y: 200}, 0)
	if !s.typing {
		t.Fatal("double clicking the text did not open it")
	}
	if s.text != "改这里" {
		t.Errorf("the field holds %q, want the text as it was", s.text)
	}
}

func TestClickingElsewhereSettlesTheText(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)

	s.tool = editor.KindText
	tt.ClickAt(ui.Point{X: 200, Y: 200})
	tt.Type("第一句")
	if !s.typing {
		t.Fatal("the click did not start a text")
	}
	tt.ClickAt(ui.Point{X: 420, Y: 420})
	if s.typing {
		t.Error("the text is still being typed after a click elsewhere")
	}
	if s.board.Len() != 1 {
		t.Fatalf("board holds %d shapes, want the text", s.board.Len())
	}
	if got := s.board.Shapes()[0].Text; got != "第一句" {
		t.Errorf("the shape holds %q, want 第一句", got)
	}
}

func TestEscapeKeepsTheTextItWasEditing(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)
	writeText(t, s, tt, image.Pt(200, 200), "别动我")

	tt.PressButton(ui.Point{X: 200, Y: 200}, 0, 2)
	tt.ReleaseButton(ui.Point{X: 200, Y: 200}, 0)
	if !s.typing {
		t.Fatal("double clicking the text did not open it")
	}
	tt.Type("改了")
	tt.Key(0, ui.KeyEscape)
	if s.typing {
		t.Error("the text is still being typed after Escape")
	}
	if s.board.Len() != 1 {
		t.Fatalf("board holds %d shapes, want the text back", s.board.Len())
	}
	if got := s.board.Shapes()[0].Text; got != "别动我" {
		t.Errorf("the shape holds %q, want the text as it was", got)
	}
}

func TestClickingPlacesNumberedBadges(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)
	s.tool = editor.KindBadge

	tt.Press(ui.Point{X: 150, Y: 150}, 0)
	tt.Release(ui.Point{X: 150, Y: 150})
	tt.Press(ui.Point{X: 220, Y: 180}, 0)
	tt.Release(ui.Point{X: 220, Y: 180})

	shapes := s.board.Shapes()
	if len(shapes) != 2 {
		t.Fatalf("board holds %d shapes, want 2 badges", len(shapes))
	}
	for i, want := range []string{"1", "2"} {
		if shapes[i].Kind != editor.KindBadge {
			t.Errorf("shape %d is kind %v, want a badge", i, shapes[i].Kind)
		}
		if shapes[i].Text != want {
			t.Errorf("badge %d shows %q, want %q", i, shapes[i].Text, want)
		}
	}
}

func TestCroppingDropsTheShapesItLeavesOut(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)

	// A shape in the corner the crop leaves out, and one it keeps.
	tt.Press(ui.Point{X: 120, Y: 110}, 0)
	tt.MoveTo(ui.Point{X: 150, Y: 140})
	tt.Release(ui.Point{X: 150, Y: 140})
	tt.Press(ui.Point{X: 210, Y: 190}, 0)
	tt.MoveTo(ui.Point{X: 230, Y: 210})
	tt.Release(ui.Point{X: 230, Y: 210})
	if s.board.Len() != 2 {
		t.Fatalf("board holds %d shapes, want 2", s.board.Len())
	}

	button, ok := s.bar.Tool(editor.KindCrop)
	if !ok {
		t.Fatal("the toolbar has no crop tool")
	}
	tt.ClickAt(ui.Point{X: button.Rect.X + button.Rect.W/2, Y: button.Rect.Y + button.Rect.H/2})
	tt.Press(ui.Point{X: 200, Y: 180}, 0)
	tt.MoveTo(ui.Point{X: 280, Y: 240})
	tt.Release(ui.Point{X: 280, Y: 240})

	if got := s.board.Len(); got != 1 {
		t.Fatalf("board holds %d shapes, want the one the crop kept", got)
	}
	if box := s.board.Shapes()[0].Bounds(); box.Empty() || box.Min.X < 0 || box.Min.Y < 0 {
		t.Errorf("the kept shape sits at %v, want it inside the crop", box)
	}
}

func TestCropToolKeepsTheDraggedPart(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)

	button, ok := s.bar.Tool(editor.KindCrop)
	if !ok {
		t.Fatal("the toolbar has no crop tool")
	}
	tt.ClickAt(ui.Point{X: button.Rect.X + button.Rect.W/2, Y: button.Rect.Y + button.Rect.H/2})

	tt.Press(ui.Point{X: 150, Y: 150}, 0)
	tt.MoveTo(ui.Point{X: 250, Y: 220})
	tt.Release(ui.Point{X: 250, Y: 220})

	if got, want := s.selection(), (ui.Rect{X: 150, Y: 150, W: 100, H: 70}); got != want {
		t.Errorf("selection = %+v, want %+v", got, want)
	}
	// Two capture pixels a DIP in this window.
	if got, want := s.crop.Bounds().Dx(), 200; got != want {
		t.Errorf("crop is %d wide, want %d", got, want)
	}
	if got, want := s.crop.Bounds().Dy(), 140; got != want {
		t.Errorf("crop is %d tall, want %d", got, want)
	}
	if s.tool != editor.KindRect {
		t.Errorf("the toolbar is on %v, want a drawing tool", s.tool)
	}
}

func TestToolbarUndo(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)

	tt.Press(ui.Point{X: 150, Y: 150}, 0)
	tt.MoveTo(ui.Point{X: 220, Y: 200})
	tt.Release(ui.Point{X: 220, Y: 200})
	if s.board.Len() != 1 {
		t.Fatalf("board holds %d shapes, want 1", s.board.Len())
	}

	button, ok := s.bar.Button(editor.CommandUndo)
	if !ok {
		t.Fatal("the toolbar has no undo button")
	}
	tt.ClickAt(ui.Point{X: button.Rect.X + button.Rect.W/2, Y: button.Rect.Y + button.Rect.H/2})
	if s.board.Len() != 0 {
		t.Errorf("undo left %d shapes", s.board.Len())
	}
}

func TestShiftDragCoversTheRegion(t *testing.T) {
	var got image.Image
	s, tt := open(t, func(img image.Image, _ Choice) error { got = img; return nil })
	selectArea(t, tt)
	s.tool = editor.KindMosaic
	s.shift = true

	// A drag with Shift held, which the tester cannot hold down for a move.
	s.beginShape(ui.Point{X: 150, Y: 150})
	s.extendShape(ui.Point{X: 250, Y: 220})
	s.commitShape()

	shapes := s.board.Shapes()
	if len(shapes) != 1 {
		t.Fatalf("board holds %d shapes, want the box", len(shapes))
	}
	if shapes[0].Kind != editor.KindMosaic {
		t.Errorf("the drag drew a %v, want a mosaic", shapes[0].Kind)
	}
	// Two capture pixels a DIP, from the selection's corner at 100,100.
	if box, want := shapes[0].Rect(), image.Rect(100, 100, 300, 240); box != want {
		t.Errorf("the box is %v, want %v", box, want)
	}

	tt.MoveTo(ui.Point{X: 120, Y: 120})
	tt.Key(0, ui.KeyEnter)
	if got == nil {
		t.Fatal("nothing was delivered")
	}
	// The squares grow past the box to the grid of the capture.
	if !squares(got, image.Rect(96, 96, 300, 240)) {
		t.Error("the mosaic left the capture's own pixels inside the box")
	}
	if squares(got, image.Rect(320, 260, 400, 300)) {
		t.Error("the mosaic reached past the box")
	}
}

func TestTheMosaicFrameFollowsTheDrag(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)
	s.tool = editor.KindMosaic
	s.shift = true

	s.beginShape(ui.Point{X: 150, Y: 150})
	s.extendShape(ui.Point{X: 250, Y: 220})

	area := s.mosaic.Area(s.draft)
	x0, y0 := s.toWindow(area.Min)
	x1, _ := s.toWindow(area.Max)
	// A pointer move draws the frame the draft is in.
	tt.MoveTo(ui.Point{X: 120, Y: 120})
	if !isAccent(tt.Image().At(int((x0+x1)/2), int(y0))) {
		t.Error("the box being dragged has no frame")
	}

	s.commitShape()
	tt.MoveTo(ui.Point{X: 130, Y: 130})
	if isAccent(tt.Image().At(int((x0+x1)/2), int(y0))) {
		t.Error("the frame stayed after the drag")
	}
}

// isAccent reports whether c is the green the selection and the frames of the
// mosaics are drawn in.
func isAccent(c color.Color) bool {
	r, g, b, _ := c.RGBA()
	return r>>8 < 90 && g>>8 > 150 && b>>8 < 130
}

func TestDraggingPaintsWithTheBrush(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)

	button, ok := s.bar.Tool(editor.KindMosaic)
	if !ok {
		t.Fatal("the toolbar has no mosaic tool")
	}
	tt.ClickAt(ui.Point{X: button.Rect.X + button.Rect.W/2, Y: button.Rect.Y + button.Rect.H/2})
	tt.Press(ui.Point{X: 150, Y: 150}, 0)
	tt.MoveTo(ui.Point{X: 200, Y: 180})
	tt.MoveTo(ui.Point{X: 250, Y: 200})
	tt.Release(ui.Point{X: 250, Y: 200})

	shapes := s.board.Shapes()
	if len(shapes) != 1 {
		t.Fatalf("board holds %d shapes, want the brush's", len(shapes))
	}
	if shapes[0].Kind != editor.KindMosaicBrush {
		t.Fatalf("the drag drew a %v, want a brush stroke", shapes[0].Kind)
	}
	if len(shapes[0].Pts) < 3 {
		t.Errorf("the trail is %d points, want it to follow the pointer", len(shapes[0].Pts))
	}
	// The brush is four times the stroke width the toolbar shows.
	if want := s.width * s.scale() * 4; shapes[0].Width != want {
		t.Errorf("the brush is %g wide, want the %g it stands for", shapes[0].Width, want)
	}
}

func TestEscapeCancels(t *testing.T) {
	s, tt := open(t, nil)
	tt.Key(0, ui.KeyEscape)

	select {
	case err := <-s.results:
		if !errors.Is(err, ErrCanceled) {
			t.Errorf("err = %v, want ErrCanceled", err)
		}
	default:
		t.Fatal("Escape reported nothing")
	}
}

func TestPickEndsAtTheDrag(t *testing.T) {
	s, tt := open(t, nil)
	s.pickOnly = true
	selectArea(t, tt)

	if !s.finished {
		t.Fatal("the drag left the window open")
	}
	if want := (region.Rect{X: 100, Y: 100, W: 200, H: 150}); s.picked != want {
		t.Errorf("picked %+v, want %+v", s.picked, want)
	}
	// What comes next is a film of that part, not a tool over it.
	if s.phase != phaseSelect {
		t.Errorf("phase = %v, want the selection alone", s.phase)
	}
	select {
	case err := <-s.results:
		if err != nil {
			t.Errorf("err = %v, want none", err)
		}
	default:
		t.Fatal("nothing was reported")
	}
}

func TestPickCancelsWithEscape(t *testing.T) {
	s, tt := open(t, nil)
	s.pickOnly = true
	tt.Key(0, ui.KeyEscape)

	select {
	case err := <-s.results:
		if !errors.Is(err, ErrCanceled) {
			t.Errorf("err = %v, want ErrCanceled", err)
		}
	default:
		t.Fatal("Escape reported nothing")
	}
}

func TestClickSelectsTheWholeScreen(t *testing.T) {
	s, tt := open(t, nil)
	tt.Press(ui.Point{X: 120, Y: 120}, 0)
	tt.Release(ui.Point{X: 120, Y: 120})

	if s.phase != phaseEdit {
		t.Fatal("a click did not start the editor")
	}
	if want := image.Rect(0, 0, 1200, 800); s.crop.Bounds() != want {
		t.Errorf("crop = %v, want the whole screen %v", s.crop.Bounds(), want)
	}
}

func TestClickSelectsTheWindowUnderThePointer(t *testing.T) {
	src := screen(1200, 800)
	window := image.Rect(200, 100, 600, 400)
	s := newSelector(Options{
		Image:   src,
		Source:  src.Bounds(),
		Place:   mygo.Rectangle{Width: 600, Height: 400},
		Windows: []Window{{Rect: window, App: "Test"}},
	}, nil)
	tt := ui.NewTester(s.view, 600, 400)

	// The window covers 100,50 to 300,200 in the window's DIPs.
	tt.Press(ui.Point{X: 150, Y: 120}, 0)
	tt.Release(ui.Point{X: 150, Y: 120})

	if s.phase != phaseEdit {
		t.Fatal("the click did not start the editor")
	}
	if got := s.crop.Bounds(); got != image.Rect(0, 0, window.Dx(), window.Dy()) {
		t.Errorf("crop = %v, want the window %dx%d", got, window.Dx(), window.Dy())
	}
}

func TestTipsShowOnHover(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)

	before := append([]uint8(nil), tt.Image().Pix...)
	button, ok := s.bar.Tool(editor.KindMosaic)
	if !ok {
		t.Fatal("the toolbar has no mosaic tool")
	}
	tt.MoveTo(ui.Point{X: button.Rect.X + button.Rect.W/2, Y: button.Rect.Y + button.Rect.H/2})
	tt.Advance(editor.TipDelay + 100*time.Millisecond)

	if got := tt.Image().Pix; bytes.Equal(before, got) {
		t.Fatal("resting on a button drew no tip")
	}
}

// TestRenderEditor draws the editor for KACHA_DEMO_OUT, so that the toolbar
// and the shapes can be looked at without a desktop.
func TestRenderEditor(t *testing.T) {
	out := os.Getenv("KACHA_DEMO_OUT")
	if out == "" {
		t.Skip("KACHA_DEMO_OUT is not set")
	}
	src := screen(2000, 1280)
	var delivered image.Image
	s := newSelector(Options{
		Image:  src,
		Source: src.Bounds(),
		Place:  mygo.Rectangle{Width: 1000, Height: 640},
	}, func(img image.Image, _ Choice) error { delivered = img; return nil })
	tt := ui.NewTester(s.view, 1000, 640)

	tt.Press(ui.Point{X: 120, Y: 110}, 0)
	tt.MoveTo(ui.Point{X: 700, Y: 530})
	tt.Release(ui.Point{X: 700, Y: 530})

	steps := []struct {
		kind editor.Kind
		from [2]float32
		to   [2]float32
	}{
		{editor.KindRect, [2]float32{430, 120}, [2]float32{650, 240}},
		{editor.KindArrow, [2]float32{180, 470}, [2]float32{560, 380}},
		{editor.KindMosaic, [2]float32{250, 140}, [2]float32{395, 230}},
	}
	for _, step := range steps {
		button, ok := s.bar.Tool(step.kind)
		if !ok {
			t.Fatalf("the toolbar has no %v", step.kind)
		}
		tt.ClickAt(ui.Point{X: button.Rect.X + button.Rect.W/2, Y: button.Rect.Y + button.Rect.H/2})
		tt.Press(ui.Point{X: step.from[0], Y: step.from[1]}, 0)
		tt.MoveTo(ui.Point{X: step.to[0], Y: step.to[1]})
		tt.Release(ui.Point{X: step.to[0], Y: step.to[1]})
	}

	text, ok := s.bar.Tool(editor.KindText)
	if !ok {
		t.Fatal("the toolbar has no text tool")
	}
	tt.ClickAt(ui.Point{X: text.Rect.X + text.Rect.W/2, Y: text.Rect.Y + text.Rect.H/2})
	tt.ClickAt(ui.Point{X: 455, Y: 285})
	tt.Type("改这里")
	tt.Key(0, ui.KeyEnter)

	// Two badges, to show the numbers the tool gives them.
	badge, ok := s.bar.Tool(editor.KindBadge)
	if !ok {
		t.Fatal("the toolbar has no number tool")
	}
	tt.ClickAt(ui.Point{X: badge.Rect.X + badge.Rect.W/2, Y: badge.Rect.Y + badge.Rect.H/2})
	tt.ClickAt(ui.Point{X: 462, Y: 150})
	tt.ClickAt(ui.Point{X: 545, Y: 268})

	// Rest on a button, so that its tip shows in the picture.
	if button, ok := s.bar.Tool(editor.KindMosaic); ok {
		tt.MoveTo(ui.Point{X: button.Rect.X + button.Rect.W/2, Y: button.Rect.Y + button.Rect.H/2})
		tt.Advance(editor.TipDelay + 100*time.Millisecond)
	}
	if err := writePNG(out, tt.Image()); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	if delivered == nil {
		t.Fatal("nothing was delivered")
	}
	if err := writePNG(strings.TrimSuffix(out, ".png")+"-shot.png", delivered); err != nil {
		t.Fatal(err)
	}
}

// hasRed reports whether img holds a pixel of the default color.
func hasRed(img image.Image) bool {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if r, g, bl, _ := img.At(x, y).RGBA(); r > 0xd000 && g < 0x6000 && bl < 0x6000 {
				return true
			}
		}
	}
	return false
}

// pickEmoji presses the emoji tool, takes the emoji at index of the panel it
// offers, and returns what it put on the capture.
func pickEmoji(t *testing.T, s *selector, tt *ui.Tester, index int) string {
	t.Helper()
	button, ok := s.bar.Tool(editor.KindEmoji)
	if !ok {
		t.Fatal("the toolbar has no emoji tool")
	}
	tt.ClickAt(ui.Point{X: button.Rect.X + button.Rect.W/2, Y: button.Rect.Y + button.Rect.H/2})
	if !s.pickerOpen {
		t.Fatal("the emoji tool showed no panel")
	}
	if index < 0 || index >= len(s.picker.Buttons) {
		t.Fatalf("the panel holds %d emoji", len(s.picker.Buttons))
	}
	cell := s.picker.Buttons[index]
	tt.ClickAt(ui.Point{X: cell.Rect.X + cell.Rect.W/2, Y: cell.Rect.Y + cell.Rect.H/2})
	if s.pickerOpen {
		t.Error("picking an emoji left the panel open")
	}
	return cell.Action.Emoji
}

func TestEmojiLandsInTheSelection(t *testing.T) {
	var got image.Image
	s, tt := open(t, func(img image.Image, _ Choice) error { got = img; return nil })
	selectArea(t, tt)

	emoji := pickEmoji(t, s, tt, 2)
	shapes := s.board.Shapes()
	if len(shapes) != 1 {
		t.Fatalf("board holds %d shapes, want the emoji", len(shapes))
	}
	if shape := shapes[0]; shape.Kind != editor.KindEmoji || shape.Text != emoji {
		t.Errorf("the shape is %v %q, want the emoji", shape.Kind, shape.Text)
	}
	// Two capture pixels a DIP, from the selection's corner at 100,100: the
	// middle of the 200×150 DIP selection.
	if want := (image.Point{X: 200, Y: 150}); shapes[0].Pts[0] != want {
		t.Errorf("the emoji sits at %v, want %v", shapes[0].Pts[0], want)
	}
	if s.selected != 0 {
		t.Errorf("picked %d, want the emoji it just put there", s.selected)
	}

	tt.Key(0, ui.KeyEnter)
	if got == nil {
		t.Fatal("nothing was delivered")
	}
	if !hasFace(got, image.Rect(150, 100, 250, 200)) {
		t.Error("the emoji is not in the delivered image")
	}
}

func TestDraggingAnEmojiMovesIt(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)
	pickEmoji(t, s, tt, 2)
	// Longer than the double click window, so that the press picks the emoji
	// rather than opening the panel again.
	tt.Advance(time.Second)
	before := s.board.Shapes()[0].Pts[0]

	// Two capture pixels a DIP: the middle of the selection, where the emoji
	// was put, is 200,175 in the window's DIPs.
	tt.Press(ui.Point{X: 200, Y: 175}, 0)
	if s.selected != 0 {
		t.Fatalf("picked %d, want the emoji", s.selected)
	}
	tt.MoveTo(ui.Point{X: 240, Y: 215})
	tt.Release(ui.Point{X: 240, Y: 215})

	if s.board.Len() != 1 {
		t.Errorf("board holds %d shapes, want the emoji alone", s.board.Len())
	}
	after := s.board.Shapes()[0].Pts[0]
	if after.X <= before.X || after.Y <= before.Y {
		t.Errorf("the emoji sits at %v, want it moved from %v", after, before)
	}
}

func TestDraggingACornerResizesAnEmoji(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)
	pickEmoji(t, s, tt, 2)
	tt.Advance(time.Second)
	before := s.board.Shapes()[0].Width

	// The bottom right corner of the emoji, which the middle click picked.
	box := s.pickedBox(s.board.Shapes()[0])
	tt.Press(ui.Point{X: box.X + box.W, Y: box.Y + box.H}, 0)
	if !s.resizingEmoji {
		t.Fatal("a corner of the emoji started no resize")
	}
	tt.MoveTo(ui.Point{X: box.X + box.W + 60, Y: box.Y + box.H + 60})
	tt.Release(ui.Point{X: box.X + box.W + 60, Y: box.Y + box.H + 60})

	if s.resizingEmoji {
		t.Error("the resize went on after the pointer came up")
	}
	if after := s.board.Shapes()[0].Width; after <= before {
		t.Errorf("the emoji is %g big, want it grown from %g", after, before)
	}
	if s.board.Len() != 1 {
		t.Errorf("board holds %d shapes, want the emoji alone", s.board.Len())
	}
}

func TestTheEmojiButtonPutsItsPanelAway(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)
	button, ok := s.bar.Tool(editor.KindEmoji)
	if !ok {
		t.Fatal("the toolbar has no emoji tool")
	}
	at := func() { tt.ClickAt(ui.Point{X: button.Rect.X + button.Rect.W/2, Y: button.Rect.Y + button.Rect.H/2}) }

	at()
	if !s.pickerOpen {
		t.Fatal("the emoji tool showed no panel")
	}
	at()
	if s.pickerOpen {
		t.Error("a second press left the panel open")
	}
	at()
	if !s.pickerOpen {
		t.Error("a third press showed no panel again")
	}
}

func TestEscapeClosesTheEmojiPanel(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)
	button, ok := s.bar.Tool(editor.KindEmoji)
	if !ok {
		t.Fatal("the toolbar has no emoji tool")
	}
	tt.ClickAt(ui.Point{X: button.Rect.X + button.Rect.W/2, Y: button.Rect.Y + button.Rect.H/2})
	if !s.pickerOpen {
		t.Fatal("the emoji tool showed no panel")
	}

	tt.Key(0, ui.KeyEscape)
	if s.pickerOpen {
		t.Error("Escape left the panel open")
	}
	select {
	case err := <-s.results:
		t.Errorf("Escape ended the capture: %v", err)
	default:
	}
}

// hasFace reports whether img holds bright yellow inside r, as the faces of
// the emoji the panel offers do.
func hasFace(img image.Image, r image.Rectangle) bool {
	r = r.Intersect(img.Bounds())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			red, green, blue, _ := img.At(x, y).RGBA()
			if red>>8 > 200 && green>>8 > 150 && blue>>8 < 120 {
				return true
			}
		}
	}
	return false
}

// squares reports whether every Block×Block square of img inside r is one
// color, as the squares of a mosaic are.
func squares(img image.Image, r image.Rectangle) bool {
	r = r.Intersect(img.Bounds())
	if r.Empty() {
		return false
	}
	block := editor.Block
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if img.At(x, y) != img.At(x-x%block, y-y%block) {
				return false
			}
		}
	}
	return true
}

// writePNG writes img at path.
func writePNG(path string, img image.Image) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(file, img); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

func TestTextToolWritesAnAnnotation(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)

	button, ok := s.bar.Tool(editor.KindText)
	if !ok {
		t.Fatal("the toolbar has no text tool")
	}
	tt.ClickAt(ui.Point{X: button.Rect.X + button.Rect.W/2, Y: button.Rect.Y + button.Rect.H/2})
	tt.ClickAt(ui.Point{X: 160, Y: 160})
	if !s.typing {
		t.Fatal("the text field did not open")
	}
	tt.Type("kacha")
	tt.Key(0, ui.KeyEnter)

	if s.typing {
		t.Error("the text field stayed open")
	}
	if s.board.Len() != 1 {
		t.Fatalf("board holds %d shapes, want the text", s.board.Len())
	}
	if got := s.board.Shapes()[0]; got.Kind != editor.KindText || got.Text != "kacha" {
		t.Errorf("shape = %+v, want the text", got)
	}
}

func TestWindowKeepsItsCorners(t *testing.T) {
	src := screen(1200, 800)
	window := image.Rect(200, 100, 600, 400)
	s := newSelector(Options{
		Image:   src,
		Source:  src.Bounds(),
		Place:   mygo.Rectangle{Width: 600, Height: 400},
		Windows: []Window{{Rect: window, App: "Test", Round: true}},
	}, nil)
	tt := ui.NewTester(s.view, 600, 400)

	tt.Press(ui.Point{X: 150, Y: 120}, 0)
	tt.Release(ui.Point{X: 150, Y: 120})
	if s.phase != phaseEdit {
		t.Fatal("the click did not start the editor")
	}
	if _, _, _, a := s.crop.At(0, 0).RGBA(); a != 0 {
		t.Errorf("the top left corner is opaque: alpha %d", a)
	}
	if _, _, _, a := s.crop.At(60, 60).RGBA(); a == 0 {
		t.Error("the middle of the window is transparent")
	}
}

func TestToolbarMoves(t *testing.T) {
	src := screen(2000, 1280)
	s := newSelector(Options{
		Image:  src,
		Source: src.Bounds(),
		Place:  mygo.Rectangle{Width: 1000, Height: 640},
	}, nil)
	tt := ui.NewTester(s.view, 1000, 640)
	tt.Press(ui.Point{X: 120, Y: 110}, 0)
	tt.MoveTo(ui.Point{X: 700, Y: 530})
	tt.Release(ui.Point{X: 700, Y: 530})

	before := s.bar.Rect
	// The bar's padding is a handle: no button is there.
	handle := image.Pt(int(before.X+2), int(before.Y+2))
	tt.Press(ui.Point{X: float32(handle.X), Y: float32(handle.Y)}, 0)
	tt.MoveTo(ui.Point{X: float32(handle.X) + 100, Y: float32(handle.Y) - 80})
	tt.Release(ui.Point{X: float32(handle.X) + 100, Y: float32(handle.Y) - 80})

	if s.board.Len() != 0 {
		t.Errorf("dragging the toolbar drew %d shapes", s.board.Len())
	}
	if got := s.bar.Rect; got.X != before.X+100 || got.Y != before.Y-80 {
		t.Errorf("bar at %+v, want it moved by +100,-80 from %+v", got, before)
	}
}

func TestMenuBarIsClickable(t *testing.T) {
	src := screen(1200, 800)
	strip := image.Rect(0, 0, 1200, 40)
	s := newSelector(Options{
		Image:   src,
		Source:  src.Bounds(),
		Place:   mygo.Rectangle{Width: 600, Height: 400},
		Windows: []Window{{Rect: strip, App: "Menu Bar"}},
	}, nil)
	tt := ui.NewTester(s.view, 600, 400)

	tt.Press(ui.Point{X: 300, Y: 10}, 0)
	tt.Release(ui.Point{X: 300, Y: 10})

	if s.phase != phaseEdit {
		t.Fatal("the click did not start the editor")
	}
	if s.round != 0 {
		t.Errorf("round = %v, want square corners", s.round)
	}
	if got := s.crop.Bounds(); got != image.Rect(0, 0, 1200, 40) {
		t.Errorf("crop = %v, want the menu bar strip", got)
	}
}

func TestDraggingAnEdgeResizesTheSelection(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)
	before := s.selection()

	// Grab the right edge, halfway down the selection.
	right := before.X + before.W
	mid := before.Y + before.H/2
	tt.Press(ui.Point{X: right, Y: mid}, 0)
	if s.resizing == 0 {
		t.Fatal("the right edge did not start a resize")
	}
	tt.MoveTo(ui.Point{X: right - 60, Y: mid})
	tt.Release(ui.Point{X: right - 60, Y: mid})

	if got := s.selection(); got.W != before.W-60 {
		t.Errorf("width = %g, want %g", got.W, before.W-60)
	}
	if want := image.Rect(0, 0, 280, 300); s.crop.Bounds() != want {
		t.Errorf("crop = %v, want %v", s.crop.Bounds(), want)
	}
	if s.board.Len() != 0 {
		t.Errorf("resizing drew %d shapes", s.board.Len())
	}
}

func TestResizingKeepsAnnotationsInPlace(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)

	tt.Press(ui.Point{X: 150, Y: 150}, 0)
	tt.MoveTo(ui.Point{X: 220, Y: 200})
	tt.Release(ui.Point{X: 220, Y: 200})
	if s.board.Len() != 1 {
		t.Fatal("no shape to keep")
	}
	before := s.board.Shapes()[0].Pts[0]

	sel := s.selection()
	left := sel.X
	mid := sel.Y + sel.H/2
	tt.Press(ui.Point{X: left, Y: mid}, 0)
	tt.MoveTo(ui.Point{X: left + 40, Y: mid})
	tt.Release(ui.Point{X: left + 40, Y: mid})

	// The capture moved 40 DIPs, so the shape moved back by as many pixels.
	if got, want := s.board.Shapes()[0].Pts[0].X, before.X-80; got != want {
		t.Errorf("shape at x=%d, want %d", got, want)
	}
	if s.crop.Bounds().Dx() != 320 {
		t.Errorf("crop width = %d, want 320", s.crop.Bounds().Dx())
	}
}

// TestTheCaptureGoesAsAnRGBA covers the copy mygo would make: it shows the
// pixels of an RGBA as they are, and copies any other kind of image, which
// the capture avoids by going as one.
func TestTheCaptureGoesAsAnRGBA(t *testing.T) {
	picture := image.NewNRGBA(image.Rect(0, 0, 4, 3))
	picture.SetNRGBA(1, 1, color.NRGBA{R: 10, G: 20, B: 30, A: 255})

	got, ok := asRGBA(picture).(*image.RGBA)
	if !ok {
		t.Fatalf("asRGBA gave %T, want *image.RGBA", asRGBA(picture))
	}
	if got.Bounds() != image.Rect(0, 0, 4, 3) {
		t.Errorf("bounds = %v, want the picture's", got.Bounds())
	}
	if got.Stride != 4*4 {
		t.Errorf("stride = %d, want 16, which mygo shows without a copy", got.Stride)
	}
	if r, g, b, a := got.At(1, 1).RGBA(); r>>8 != 10 || g>>8 != 20 || b>>8 != 30 || a>>8 != 255 {
		t.Errorf("pixel = %d,%d,%d,%d, want 10,20,30,255", r>>8, g>>8, b>>8, a>>8)
	}

	rgba := image.NewRGBA(image.Rect(0, 0, 4, 3))
	if again := asRGBA(rgba); again != image.Image(rgba) {
		t.Error("an RGBA was copied too")
	}
}

func TestPickTakesTheWindowClicked(t *testing.T) {
	src := screen(1200, 800)
	window := image.Rect(200, 100, 600, 400)
	s := newSelector(Options{
		Image:   src,
		Source:  src.Bounds(),
		Place:   mygo.Rectangle{Width: 600, Height: 400},
		Windows: []Window{{Rect: window, App: "Test"}},
	}, nil)
	s.pickOnly = true
	tt := ui.NewTester(s.view, 600, 400)

	// The window covers 100,50 to 300,200 in the window's DIPs.
	tt.Press(ui.Point{X: 150, Y: 120}, 0)
	tt.Release(ui.Point{X: 150, Y: 120})

	if want := (region.Rect{X: 100, Y: 50, W: 200, H: 150}); s.picked != want {
		t.Errorf("picked %+v, want the window at %+v", s.picked, want)
	}
}

// TestPointerMoveDoesNotRebuildTheOverlay covers the retained canvas: a
// move of the pointer paints, and makes, measures, lays out and shapes
// nothing anew.
func TestPointerMoveDoesNotRebuildTheOverlay(t *testing.T) {
	_, tt := open(t, nil)
	selectArea(t, tt)

	before := tt.Stats()
	for i := range 10 {
		tt.MoveTo(ui.Point{X: 200 + float32(i)*5, Y: 200 + float32(i)*3})
	}
	got := tt.Stats()
	if d := got.Frames - before.Frames; d != 10 {
		t.Errorf("painted %d moves in %d frames, want 10", 10, d)
	}
	if d := got.Painted - before.Painted; d == 0 {
		t.Error("a pointer move painted nothing")
	}
	if d := got.Made - before.Made; d != 0 {
		t.Errorf("a pointer move made %d nodes, want none", d)
	}
	if d := got.Measured - before.Measured; d != 0 {
		t.Errorf("a pointer move measured %d nodes, want none", d)
	}
	if d := got.Arranged - before.Arranged; d != 0 {
		t.Errorf("a pointer move laid out %d nodes, want none", d)
	}
	if d := got.Shaped - before.Shaped; d != 0 {
		t.Errorf("a pointer move shaped %d texts, want none", d)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
}

// TestPointerMoveReusesTheToolbarLayout keeps the toolbar's localized
// buttons from being made again for every frame of a hover.
func TestPointerMoveReusesTheToolbarLayout(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)
	tt.MoveTo(ui.Point{X: 200, Y: 200})
	if len(s.barTemplate.Buttons) == 0 {
		t.Fatal("the toolbar was not laid out")
	}
	first := &s.barTemplate.Buttons[0]
	for i := range 5 {
		tt.MoveTo(ui.Point{X: 210 + float32(i), Y: 210 + float32(i)})
	}
	if got := &s.barTemplate.Buttons[0]; got != first {
		t.Error("a pointer move laid the toolbar out again")
	}
}

// TestResizingTheSelectionReusesTheToolbarLayout covers the drag that
// moves only the selection: the buttons stay, and only the bar is placed.
func TestResizingTheSelectionReusesTheToolbarLayout(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)
	if _, ok := s.edgeAt(ui.Point{X: 300, Y: 200}); !ok {
		t.Fatal("the selection has no edge to drag")
	}
	tt.Press(ui.Point{X: 300, Y: 200}, 0)
	first := &s.barTemplate.Buttons[0]
	before := tt.Stats()
	for i := range 8 {
		tt.MoveTo(ui.Point{X: 300 + float32(i), Y: 200})
	}
	got := tt.Stats()
	tt.Release(ui.Point{X: 310, Y: 200})

	if &s.barTemplate.Buttons[0] != first {
		t.Error("resizing the selection laid the toolbar's buttons out again")
	}
	if d := got.Made - before.Made; d != 0 {
		t.Errorf("resizing made %d nodes, want none", d)
	}
}

// TestTypingDoesNotRebuildTheOverlay covers the field that follows its
// signal: a key paints the field, and remakes nothing.
func TestTypingDoesNotRebuildTheOverlay(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)
	s.tool = editor.KindText
	tt.ClickAt(ui.Point{X: 200, Y: 200})
	if !s.typing {
		t.Fatal("the click did not start a text")
	}
	before := tt.Stats()
	tt.Type("hello")
	got := tt.Stats()
	if d := got.Made - before.Made; d != 0 {
		t.Errorf("typing made %d nodes, want none", d)
	}
	if d := got.Measured - before.Measured; d != 0 {
		t.Errorf("typing measured %d nodes, want none", d)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
}

// TestTheToolbarFollowsTheLanguage covers the cache of the toolbar's
// buttons: a new language lays them out again, with its tips.
func TestTheToolbarFollowsTheLanguage(t *testing.T) {
	s, tt := open(t, nil)
	selectArea(t, tt)
	if len(s.barTemplate.Buttons) <= len(editor.Tools()) {
		t.Fatal("the toolbar has no swatches")
	}
	tip := s.barTemplate.Buttons[len(editor.Tools())].Tip
	if tip == "" {
		t.Fatal("a swatch of the toolbar has no tip")
	}

	tt.SetLocale("zh-Hans")
	tt.Frame()
	want := locales.In("zh-Hans").ShapeColor(locales.In("zh-Hans").ColorRed())
	if got := s.barTemplate.Buttons[len(editor.Tools())].Tip; got != want {
		t.Errorf("the tip is %q after a change of language, want %q", got, want)
	}
}
