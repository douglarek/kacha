package settings

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestPickingAShortcutRemakesOnlyTheShortcutRows covers the region the keys
// follow: the login item and the update button stay mounted while the field
// of a shortcut changes, and the switch's signal paints without making a
// node.
func TestPickingAShortcutRemakesOnlyTheShortcutRows(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("APPDATA", t.TempDir())
	noBundle(t)
	value = Settings{Shortcut: DefaultShortcut, RecordShortcut: DefaultRecordShortcut}
	picking = ""
	onApply = nil
	initView()

	tt := ui.NewTester(view, 460, 324)
	before := tt.Stats()
	picking = "capture"
	touch()
	tt.Frame()
	got := tt.Stats()
	added := got.Made - before.Made
	if added == 0 {
		t.Fatal("picking a shortcut made no field")
	}
	if added >= before.Made {
		t.Errorf("picking a shortcut made %d nodes, the whole window makes %d: the rows that do not follow the field were remade", added, before.Made)
	}

	before = got
	launchAtLogin.Set(true)
	tt.Frame()
	got = tt.Stats()
	if d := got.Made - before.Made; d != 0 {
		t.Errorf("the login switch made %d nodes, want none", d)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
}
