package tabs

import "testing"

const permScreen = `● Reading ~/.cache/remarkabit/chat/drawings/a.png
  ⎿  ~/.cache/remarkabit/chat/drawings/a.png
────────────────────────────────────────────────────────────────────────────────
 Read file
╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
 Read(/home/buk/.cache/remarkabit/chat/drawings/a.png)
╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
 Do you want to proceed?
 ❯ 1. Yes
   2. Yes, allow reading from /home/buk/.cache/remarkabit/chat/drawings during
      this session
   3. No
 tab to amend · ctrl+x r to report unwanted prompt · esc to cancel
`

func TestParsePermissionMenu(t *testing.T) {
	q, ok := parseMenu(permScreen)
	if !ok {
		t.Fatal("menu not found")
	}
	want := "Read file  Read(/home/buk/.cache/remarkabit/chat/drawings/a.png)  Do you want to proceed?"
	if q.Text != want {
		t.Errorf("text %q\nwant %q", q.Text, want)
	}
	if len(q.Options) != 3 || q.Options[1].Label != "Yes, allow reading from /home/buk/.cache/remarkabit/chat/drawings during this session" || q.Options[2].Label != "No" {
		t.Errorf("options %+v", q.Options)
	}
	if !q.Whole || q.ID == "" || !q.Fits() {
		t.Errorf("whole %v id %q fits %v", q.Whole, q.ID, q.Fits())
	}
}

func TestNoMenuInPlainReply(t *testing.T) {
	scr := "● Steps:\n  1. Build it\n  2. Test it\n───────\n❯ \n───────\n  ⏵⏵ accept edits on\n"
	if _, ok := parseMenu(scr); ok {
		t.Error("a numbered list in a reply is not a menu")
	}
}
