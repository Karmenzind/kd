package complete

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func texts(cs []Candidate) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Text
	}
	return out
}

func TestCandidatesOfferWholeWordsWhenFewMatch(t *testing.T) {
	got := Candidates("zon", nil, nil, 12)
	if want := []string{"zone", "zones"}; !reflect.DeepEqual(texts(got), want) {
		t.Fatalf("Candidates(zon) = %q, want %q", texts(got), want)
	}
	for _, c := range got {
		if c.Fragment() || c.Description() != "" {
			t.Fatalf("whole word %+v is described as a fragment", c)
		}
	}
}

func TestCandidatesOfferFragmentsWhenManyMatch(t *testing.T) {
	got := Candidates("acc", nil, nil, 12)
	if len(got) < 2 || len(got) > 12 {
		t.Fatalf("Candidates(acc) gave %d candidates, want 2 to %d: %q", len(got), 12, texts(got))
	}
	var account *Candidate
	for i, c := range got {
		if c.Text == "account" {
			account = &got[i]
		}
	}
	if account == nil || !account.Fragment() || account.Words < 2 || account.Examples[0] != "account" {
		t.Fatalf("Candidates(acc) = %+v, want the fragment account standing for account, accounts, ...", got)
	}
	if d := account.Description(); !strings.HasPrefix(d, "account, ") || !strings.HasSuffix(d, "…") {
		t.Fatalf("description = %q", d)
	}
}

// Words known only from the local cache are offered after every word of the
// word list, and only those that fit.
func TestCandidatesAddCachedWordsLast(t *testing.T) {
	cached := []string{"zonal", "zonation", "zone", "Zoned", "zon-x", "zoology"}
	got := Candidates("zon", nil, cached, 12)
	if want := []string{"zone", "zones", "zonal", "zonation"}; !reflect.DeepEqual(texts(got), want) {
		t.Fatalf("Candidates(zon) = %q, want %q", texts(got), want)
	}

	// A branch of cached words alone comes after the word-list branches.
	got = Candidates("acc", nil, []string{"accablement", "accablements", "accabled"}, 12)
	last := got[len(got)-1]
	if !strings.HasPrefix(last.Text, "accab") {
		t.Fatalf("Candidates(acc) = %q, want the cached accab... branch last", texts(got))
	}
	if !strings.HasPrefix(got[0].Text, "acco") {
		t.Fatalf("Candidates(acc) = %q, want a word-list branch first", texts(got))
	}

	// A looked-up word still comes before the word list.
	got = Candidates("zon", map[string]int{"zonation": 1}, cached, 12)
	if got[0].Text != "zonation" {
		t.Fatalf("Candidates(zon) = %q, want the looked-up zonation first", texts(got))
	}
}

func TestCandidatesPutLookedUpWordsFirst(t *testing.T) {
	got := Candidates("ac", map[string]int{"acquiesce": 1}, nil, 12)
	if len(got) == 0 || !strings.HasPrefix("acquiesce", got[0].Text) {
		t.Fatalf("Candidates(ac) = %q, want a candidate for the looked-up acquiesce first", texts(got))
	}
	// A looked-up word missing from the word list is still offered.
	got = Candidates("zymu", map[string]int{"zymurgy": 2}, nil, 12)
	if want := []string{"zymurgy"}; !reflect.DeepEqual(texts(got), want) {
		t.Fatalf("Candidates(zymu) = %q, want %q", texts(got), want)
	}
}

func TestCandidatesKeepTypedCase(t *testing.T) {
	for _, c := range Candidates("Zon", nil, nil, 12) {
		if !strings.HasPrefix(c.Text, "Zon") {
			t.Fatalf("candidate %q drops the typed Zon", c.Text)
		}
	}
	if len(Candidates("Zon", nil, nil, 12)) == 0 {
		t.Fatal("Candidates(Zon) is empty")
	}
}

func TestCandidatesOfNonWords(t *testing.T) {
	for _, prefix := range []string{"", "银", "a-", "it's", "3d", "xyzzyq"} {
		if got := Candidates(prefix, map[string]int{"银行": 3}, nil, 12); len(got) != 0 {
			t.Errorf("Candidates(%q) = %q, want none", prefix, texts(got))
		}
	}
}

// Every prefix of the word list gets candidates that lengthen it, never more
// than 12, never repeated, and never one lone fragment, which a
// shell would complete alone and then stop.
func TestCandidatesInvariants(t *testing.T) {
	prefixes := map[string]bool{}
	for _, line := range strings.Split(wordList, "\n") {
		w := strings.TrimSpace(line)
		if w == "" || w[0] == '#' {
			continue
		}
		for n := 1; n <= min(4, len(w)); n++ {
			prefixes[w[:n]] = true
		}
	}
	for p := range prefixes {
		got := Candidates(p, nil, nil, 12)
		if len(got) == 0 || len(got) > 12 {
			t.Fatalf("Candidates(%q) gave %d candidates", p, len(got))
		}
		if len(got) == 1 && got[0].Fragment() {
			t.Fatalf("Candidates(%q) = lone fragment %+v", p, got[0])
		}
		seen := map[string]bool{}
		for _, c := range got {
			if !strings.HasPrefix(c.Text, p) || seen[c.Text] {
				t.Fatalf("Candidates(%q) = %q", p, texts(got))
			}
			seen[c.Text] = true
		}
	}
}

func TestAllWords(t *testing.T) {
	words := AllWords(map[string]int{"zymurgy": 1, "about": 1})
	if len(words) != 10001 || words[0] != "about" || words[1] != "zymurgy" || words[2] != "the" {
		t.Fatalf("AllWords gave %d words starting %q", len(words), words[:3])
	}
}

func TestHistory(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("counter-202611.json", `{"accommodate": 2, "acommodate": 1, "银行": 4, "look up": 1}`)
	write("counter-202612.json", `{"accommodate": 1, "zymurgy": 1}`)
	write("counter-202610.json", `not json`)
	write("online_not_found", "acommodate\nzzz\n")

	got := History(dir, filepath.Join(dir, "online_not_found"))
	want := map[string]int{"accommodate": 3, "zymurgy": 1}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("History = %v, want %v", got, want)
	}

	if got := History(filepath.Join(dir, "missing"), filepath.Join(dir, "missing")); len(got) != 0 {
		t.Fatalf("History of a missing directory = %v", got)
	}
}
