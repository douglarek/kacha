package settings

import (
	"runtime"
	"strings"
	"sync"

	"github.com/douglarek/kacha/internal/macwin"
	"github.com/douglarek/kacha/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Logf, when set, records what the settings could not do.
var Logf = func(format string, any ...any) {}

// stopShortcut releases the global shortcut while the user picks another,
// so that its keys reach the window.
var stopShortcut = func() { mygo.GlobalShortcut.UnregisterAll() }

// syncLoginItem puts the login item where the settings say, which the tests
// leave to the system they run on.
var syncLoginItem = SyncLoginItem

var (
	mu    sync.Mutex
	win   *mygo.Window
	value Settings
	// picking is the shortcut the field takes keys for, "capture" or "record",
	// and empty while it takes none.
	picking   string
	stopWatch func()
	onApply   func(Settings)
	// gen versions what the window shows: the settings it builds inside
	// ui.DynamicOn read it, and are made anew when touch bumps it, as the
	// view itself runs once.
	gen *ui.Signal[uint64]
	// launchAtLogin is the login item the switch binds, kept in step with
	// value.LaunchAtLogin.
	launchAtLogin *ui.Signal[bool]
)

// initView makes the state the window's tree follows.
func initView() {
	gen = ui.NewSignal(uint64(0))
	launchAtLogin = ui.NewSignal(value.LaunchAtLogin)
}

// touch marks the settings the window shows out of date, which the next
// frame builds again. It runs on the window's thread.
func touch() {
	if gen == nil {
		initView()
	}
	gen.Update(func(n uint64) uint64 { return n + 1 })
}

// Show opens the window of the settings, or brings the open one forward.
// apply runs with the new settings whenever the user changes one.
func Show(apply func(Settings)) {
	mu.Lock()
	defer mu.Unlock()
	onApply = apply
	if win != nil && !win.IsDestroyed() {
		win.Show()
		win.Focus()
		macwin.Activate(win)
		return
	}
	value = Load()
	// The user may have turned the login item off in System Settings.
	value.LaunchAtLogin = LaunchAtLogin()
	picking = ""
	initView()
	win = mygo.NewWindow(mygo.WindowOptions{
		Title:   locales.SettingsTitle(),
		Width:   460,
		Height:  324,
		Content: ui.View(view),
	})
	win.OnClosed(func() {
		// A window closed while its shortcut was being picked leaves the
		// app without one; it gets the one it has back.
		if picking != "" {
			cancelRecording()
		}
	})
	win.Show()
	win.Focus()
	// A window of an app in the background takes no keys until the app is
	// in front and the window is the key one.
	macwin.Activate(win)
}

// view makes the settings: it runs once, so the rows read the state again
// when touch marks it changed. The colors are the theme's tokens, which
// follow the light and the dark as the window paints. The keys of a shortcut
// being picked come from WatchKeys, which the app itself cannot take before
// the field does.
func view() {
	if gen == nil {
		initView()
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20)).Children(func() {
		ui.Column().Style(s.Background(s.Palette.Surface), s.Radius(12), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Children(func() {
			// The login item and the update button do not follow the field of
			// a shortcut that is being picked, so only the rows that do are
			// made again as touch marks the field changed.
			row(locales.SettingsLaunchAtLogin(), locales.SettingsLaunchAtLoginHint(), func() {
				ui.Switch(launchAtLogin, "").OnChange(func() {
					value.LaunchAtLogin = launchAtLogin.Get()
					save()
				})
			})
			divider()
			ui.DynamicOn(gen.Get, func(uint64) {
				hint := locales.SettingsShortcutHint()
				if picking == "capture" {
					hint = locales.SettingsPressKeysHint()
				}
				row(locales.SettingsShortcut(), hint, func() {
					shortcutField("capture")
				})
				divider()
				hint = locales.SettingsRecordShortcutHint()
				if picking == "record" {
					hint = locales.SettingsPressKeysHint()
				}
				row(locales.SettingsRecordShortcut(), hint, func() {
					shortcutField("record")
				})
			})
			divider()
			row(locales.SettingsCheckUpdates(), locales.SettingsCheckUpdatesHint(), func() {
				ui.Button(locales.SettingsCheckUpdatesButton()).OnClick(updater.CheckForUpdates)
			})
		})
	})
}

// row draws a line of the settings: what it is and says, and its control.
func row(title, hint string, control func()) {
	ui.Row().Style(s.Padding(16, 13), s.Gap(16), s.Align(s.Center)).Children(func() {
		ui.Column().Style(s.Grow(1), s.Gap(3)).Children(func() {
			ui.Text(title).Style(s.FontSize(13))
			ui.Text(hint).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		})
		control()
	})
}

// divider draws the line between the rows.
func divider() {
	ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(s.Palette.Border))
}

// shortcutField draws the shortcut, or the empty field that waits for a new
// one, which a click empties and the keys fill.
func shortcutField(which string) {
	if picking == which {
		field := ui.Box().Style(s.Width(fieldWidth()), s.Height(fieldHeight), s.Background(s.Palette.Background), s.BorderWidth(2), s.BorderColor(s.Palette.Accent), s.Radius(7))
		field.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
				ui.Text(locales.SettingsPressKeys()).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted))
			})
			// The corner gives up the new shortcut, as Escape does.
			ui.Box().Style(s.Position(s.Absolute), s.Top(-7), s.Right(-7), s.Width(18), s.Height(18), s.Radius(9), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).
				OnClick(cancelRecording).Tooltip(locales.SettingsCancelShortcut()).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
					ui.Text("×").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				})
			})
		})
		return
	}
	ui.Button(shortcutKeys(shortcutOf(which))).Style(s.Width(fieldWidth())).OnClick(func() { startRecording(which) })
}

// The field of the shortcut is as large as the button of the shortcut, and
// as wide as the platform writes a shortcut: Ctrl+Shift+S takes more room
// than ⌘⇧S.
const fieldHeight = 30

// fieldWidth is the width the shortcut of this platform fits in.
func fieldWidth() float32 {
	if runtime.GOOS == "darwin" {
		return 96
	}
	return 148
}

// startRecording empties the field of the shortcut and takes the next
// combination pressed, which the app does not hold as a global one until
// then.
func startRecording(which string) {
	picking = which
	stopShortcut()
	touch()
	stopWatch = WatchKeys(func(combo string, escape bool) bool {
		if !pick(combo, escape) {
			return false
		}
		stopWatching()
		redraw()
		return true
	})
}

// stopWatch stops the monitor of the keys, if it runs.
func stopWatching() {
	if stopWatch != nil {
		stopWatch()
		stopWatch = nil
	}
}

// cancelRecording keeps the shortcut there was, as Escape does.
func cancelRecording() {
	pick("", true)
	stopWatching()
	redraw()
}

// pick takes the combination the user pressed, or keeps the one there is for
// an Escape, and reports whether it took the key.
func pick(combo string, escape bool) bool {
	switch {
	case escape:
		picking = ""
		save()
	case valid(combo) && picking != "" && !taken(combo):
		setShortcut(picking, combo)
		picking = ""
		save()
	default:
		return false
	}
	return true
}

// setShortcut puts an accelerator where the shortcut it is for lives.
func setShortcut(which, combo string) {
	if which == "record" {
		value.RecordShortcut = combo
		return
	}
	value.Shortcut = combo
}

// shortcutOf returns the accelerator the settings hold for which.
func shortcutOf(which string) string {
	if which == "record" {
		return value.RecordShortcut
	}
	return value.Shortcut
}

// taken reports whether the other shortcut already holds combo, which one
// key cannot do two things at once for.
func taken(combo string) bool {
	if picking == "record" {
		return combo == value.Shortcut
	}
	return combo == value.RecordShortcut
}

// valid tells whether combo has the modifier a global shortcut needs, and a
// key it may end with.
func valid(combo string) bool {
	return strings.Contains(combo, "+") && !strings.HasSuffix(combo, "+Escape")
}

// redraw draws the window anew, as the settings changed under the keys.
func redraw() {
	if win != nil {
		win.Update(touch)
	}
}

// ShortcutLabel writes an accelerator the way the desktop shows it, which
// the settings and the balloon of the tray say.
func ShortcutLabel(accelerator string) string { return shortcutKeys(accelerator) }

// shortcutKeys writes an accelerator the way a Mac shows it: ⌃⌥⇧⌘S, and the
// way Windows does elsewhere: Ctrl+Shift+S.
func shortcutKeys(accelerator string) string {
	if runtime.GOOS != "darwin" {
		return strings.ReplaceAll(accelerator, "CmdOrCtrl", "Ctrl")
	}
	var mods, key string
	for _, part := range strings.Split(accelerator, "+") {
		switch part {
		case "CmdOrCtrl", "Cmd", "Command":
			mods += "⌘"
		case "Ctrl", "Control":
			mods += "⌃"
		case "Alt", "Option":
			mods += "⌥"
		case "Shift":
			mods += "⇧"
		default:
			key = part
		}
	}
	return mods + key
}

// save writes the settings, and hands them to the app.
func save() {
	if err := Save(value); err != nil {
		Logf("settings: %v", err)
	}
	if err := syncLoginItem(value.LaunchAtLogin); err != nil {
		Logf("settings: %v", err)
	}
	if onApply != nil {
		onApply(value)
	}
}
