package wordfilter

import (
	"strings"
	"testing"
)

func TestCheckHits(t *testing.T) {
	for _, s := range []string{
		"fuck", "FUCK", "Fuck you", "what the fuck is this", "oh, shit.", "You bastard!",
		"a bitch", "bitches", "SHIT", "motherfucker",
	} {
		if !Check(s) {
			t.Errorf("Check(%q) = false, want true", s)
		}
	}
}

func TestCheckEvasions(t *testing.T) {
	for _, s := range []string{
		"fuuuuck", "shiiit", "sh1t", "$hit", "$h1t", "a$$", "@ss", "a55", "b1tch",
		"f.u.c.k", "f. u. c. k", "f-u-c-k", "s.h.i.t", "5h1t", "the f_u_c_k up", "f.u.u.c.k",
		"fu\u200bck", "fu\u0301ck",
	} {
		if !Check(s) {
			t.Errorf("Check(%q) = false, want true", s)
		}
	}
}

func TestCheckLeavesOrdinaryWordsAlone(t *testing.T) {
	for _, s := range []string{
		"Scunthorpe", "assess", "class", "cockpit", "Essex", "therapist", "grape",
		"The therapist assessed the class in Essex.", "Scunthorpe cockpit grape",
		"as", "classic passage", "bassoon", "Penistone", "pass the salt",
		"Room 101", "$5 and 10%", "a b c", "I am a student", "", "   ", "shift", "fuchsia",
		"455", "dose 455 mg", "5.5", "5,5", "a 455", "Dr A S S Smith", "I a m a s s", "Mississippi", "assistant", "Hancock", "peacock", "button", "Dickens",
	} {
		if Check(s) {
			t.Errorf("Check(%q) = true, want false", s)
		}
	}
}

func TestEveryListedWordIsCaught(t *testing.T) {
	if Words() < 24 {
		t.Fatalf("the list holds %d words", Words())
	}
	for _, w := range strings.Fields(wordList) {
		if w != strings.ToLower(w) {
			t.Errorf("list entry %q is not lower case", w)
		}
		if !Check(w) || !Check(strings.ToUpper(w)) || !Check("x "+w+" y") {
			t.Errorf("list entry %q is not caught", w)
		}
		if Check("x" + w) {
			t.Errorf("x%s should be an ordinary word", w)
		}
	}
}

func TestFromEnv(t *testing.T) {
	for v, on := range map[string]bool{"": false, "off": false, "on": true, " ON ": true} {
		t.Setenv(Env, v)
		f, err := FromEnv()
		if err != nil || f.On() != on {
			t.Errorf("WORD_FILTER=%q: on=%v err=%v, want on=%v", v, f.On(), err, on)
		}
	}
	t.Setenv(Env, "yes")
	if _, err := FromEnv(); err == nil {
		t.Error("WORD_FILTER=yes was accepted")
	}
	var nilFilter *Filter
	if nilFilter.On() {
		t.Error("a nil filter is on")
	}
}
