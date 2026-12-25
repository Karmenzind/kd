package main

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"
)

// completionTokensOf runs a completion request for the words before the
// cursor and returns the candidate tokens, without their descriptions.
func completionTokensOf(t *testing.T, words ...string) ([]string, cliObservation) {
	t.Helper()
	tokens, _, observation := completionLinesOf(t, words...)
	return tokens, observation
}

// completionLinesOf is completionTokensOf that also returns the descriptions,
// "" where a candidate has none. Like kd's scripts, it marks the last word,
// the one being typed, unless that is a flag.
func completionLinesOf(t *testing.T, words ...string) ([]string, []string, cliObservation) {
	t.Helper()
	words = append([]string{}, words...)
	if n := len(words); n > 0 && !strings.HasPrefix(words[n-1], "-") {
		words[n-1] = typedWordMark + words[n-1]
	}
	return completionLinesOfRequest(t, words...)
}

// completionLinesOfRequest runs a completion request with exactly the given
// arguments, as a script of any kd version sends them.
func completionLinesOfRequest(t *testing.T, words ...string) ([]string, []string, cliObservation) {
	t.Helper()
	useFakeCompletionData(t, map[string]int{"accommodate": 3})
	args := append(append([]string{}, words...), completionRequestFlag)
	// completeRoot and urfave/cli's flag completion read os.Args, as they do
	// when the shell runs kd.
	originalArgs := os.Args
	os.Args = append([]string{"kd"}, args...)
	t.Cleanup(func() { os.Args = originalArgs })

	observation, stdout, stderr, err := observeCLI(t, context.Background(), args...)
	if err != nil {
		t.Fatalf("completion %q: error = %v, stderr = %q", words, err, stderr)
	}
	var tokens, descriptions []string
	for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
		if token, description, _ := strings.Cut(line, ":"); token != "" {
			tokens = append(tokens, token)
			descriptions = append(descriptions, description)
		}
	}
	return tokens, descriptions, observation
}

// fakeDefinitions stands in for the local cache in completion tests.
var fakeDefinitions = map[string]string{
	"zone":    "n. 地带；区域",
	"zymurgy": "n. 酿造学；  发酵\t化学",
	"the":     "art. 这；那",
}

// fakeCachedWords stands in for the words of the local cache.
var fakeCachedWords = []string{"zonal", "zone", "zymase"}

// fakeCompletionLimit stands in for completion_limit.
var fakeCompletionLimit = 12

// useFakeCompletionData keeps completion away from the user's cache: history
// is the given lookups and definitions come from fakeDefinitions.
func useFakeCompletionData(t *testing.T, history map[string]int) {
	t.Helper()
	originalHistory, originalDefinitions := completionHistory, completionDefinitions
	originalCached, originalLimit := completionCachedWords, completionLimit
	t.Cleanup(func() { completionCachedWords, completionLimit = originalCached, originalLimit })
	completionCachedWords = func(prefix string) []string {
		var words []string
		for _, w := range fakeCachedWords {
			if strings.HasPrefix(w, prefix) {
				words = append(words, w)
			}
		}
		return words
	}
	completionLimit = func() int { return fakeCompletionLimit }
	completionHistory = func() map[string]int { return history }
	completionDefinitions = func(words []string) map[string]string {
		defs := map[string]string{}
		for _, w := range words {
			if d, ok := fakeDefinitions[w]; ok {
				defs[w] = d
			}
		}
		return defs
	}
	t.Cleanup(func() { completionHistory, completionDefinitions = originalHistory, originalDefinitions })
}

func TestCompletionCandidates(t *testing.T) {
	themes := []string{"temp", "wudao", "canvas"}
	tests := []struct {
		name  string
		words []string
		want  []string
	}{
		// The scripts send the word being typed last, even when it is empty;
		// completionLinesOf marks it as they do.
		{name: "flag prefix", words: []string{"--th"}, want: []string{"--theme"}},
		{name: "theme values", words: []string{"--theme", ""}, want: themes},
		{name: "theme values after short alias", words: []string{"-T", ""}, want: themes},
		{name: "theme value prefix", words: []string{"--theme", "w"}, want: []string{"wudao"}},
		{name: "completion shells", words: []string{"--completion", ""}, want: []string{"bash", "zsh", "fish", "pwsh"}},
		{name: "flags after a flag value", words: []string{"--theme", "wudao", "--j"}, want: []string{"--json"}},
		{name: "no flags after the query starts", words: []string{"hello", "-"}},
		{name: "query word", words: []string{"zon"}, want: []string{"zone", "zones", "zonal"}},
		{name: "query word after flags", words: []string{"--theme", "wudao", "-b", "zon"}, want: []string{"zone", "zones", "zonal"}},
		{name: "second query word", words: []string{"hello", "zon"}, want: []string{"zone", "zones", "zonal"}},
		{name: "word only in the cache", words: []string{"zyma"}, want: []string{"zymase"}},
		{name: "no query word typed yet", words: []string{""}},
		{name: "query words of other letters", words: []string{"银"}},
		{name: "empty command line", words: nil},
		// Scripts of older kd versions send no empty word after a value
		// flag, and no word being typed unless it starts with "-".
		{name: "old script: theme values", words: []string{"--theme"}, want: themes},
		{name: "old script: completion shells", words: []string{"--completion"}, want: []string{"bash", "zsh", "fish", "pwsh"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, observation := completionTokensOf(t, tt.words...)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("candidates = %q, want %q", got, tt.want)
			}
			if observation.rootCalls != 0 {
				t.Fatalf("root action ran %d times during completion", observation.rootCalls)
			}
		})
	}
}

// A request without the typed-word mark comes from a script of an older kd
// version, or lost its empty word (PowerShell 7.0 to 7.2 drops empty
// arguments): its last word is a finished one, and completing it would turn
// `kd zone <Tab>` into `kd zone zone`.
func TestCompletionOffersNoWordsWithoutTheMark(t *testing.T) {
	tests := []struct {
		name    string
		request []string
		want    []string
	}{
		{name: "old script after a finished word", request: []string{"zone"}},
		{name: "old script after two words", request: []string{"hello", "zon"}},
		{name: "old script after a flag value", request: []string{"--theme", "wudao"}},
		{name: "marked empty word after a finished word", request: []string{"zone", typedWordMark}},
		{name: "marked word", request: []string{"zone", typedWordMark + "zon"}, want: []string{"zone", "zones", "zonal"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _, _ := completionLinesOfRequest(t, tt.request...)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("candidates = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCompletionListsVisibleFlagsOnly(t *testing.T) {
	got, _ := completionTokensOf(t, "-")
	for _, want := range []string{"--text", "--theme", "--completion", "--update"} {
		if !contains(got, want) {
			t.Fatalf("candidates %q lack %s", got, want)
		}
	}
	for _, hidden := range []string{"--server", "--stop", "--restart", "--status", "--log-to-stream"} {
		if contains(got, hidden) {
			t.Fatalf("candidates %q include hidden flag %s", got, hidden)
		}
	}
}

// Pressing Tab after an action flag must not run that action.
func TestCompletionDoesNotRunFlagActions(t *testing.T) {
	for _, flag := range []string{"--update", "--stop", "--daemon", "--generate-config"} {
		t.Run(flag, func(t *testing.T) {
			_, observation := completionTokensOf(t, flag)
			if len(observation.flagActions) != 0 || observation.rootCalls != 0 {
				t.Fatalf("completion ran actions %q (root calls %d)", observation.flagActions, observation.rootCalls)
			}
		})
	}
}

// "completion" is an English word; enabling shell completion must not turn
// it into a subcommand.
func TestCompletionWordIsStillLookedUp(t *testing.T) {
	observation, _, _, err := observeCLI(t, context.Background(), "completion")
	if err != nil {
		t.Fatal(err)
	}
	if observation.rootCalls != 1 || observation.query != "completion" {
		t.Fatalf("query = %q (root calls %d), want the word looked up", observation.query, observation.rootCalls)
	}
}

func TestCompletionScripts(t *testing.T) {
	tests := []struct {
		args []string
		want []string
	}{
		{args: []string{"--completion", "bash"}, want: []string{"complete -o bashdefault -o default -F __kd_bash_autocomplete kd"}},
		{args: []string{"--completion=zsh"}, want: []string{"#compdef kd", "compdef _kd kd"}},
		{args: []string{"--completion", "fish"}, want: []string{"complete -c kd -f -k -a '(__kd_perform_completion)'"}},
		{args: []string{"--completion", "pwsh"}, want: []string{"Register-ArgumentCompleter -Native -CommandName kd, kd.exe", completionRequestFlag}},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			_, stdout, stderr, err := observeCLI(t, context.Background(), tt.args...)
			if err != nil {
				t.Fatalf("error = %v, stderr = %q", err, stderr)
			}
			for _, want := range tt.want {
				if !strings.Contains(stdout, want) {
					t.Fatalf("script lacks %q:\n%s", want, stdout)
				}
			}
		})
	}

	_, _, _, err := observeCLI(t, context.Background(), "--completion", "tcsh")
	if err == nil || !strings.Contains(err.Error(), "不支持的shell") {
		t.Fatalf("unsupported shell error = %v", err)
	}
}

// Query words are offered as fragments that lengthen the typed word, each
// described after the fragment mark, with looked-up words first.
func TestCompletionQueryFragments(t *testing.T) {
	tokens, descriptions, _ := completionLinesOf(t, "ac")
	if len(tokens) < 2 || len(tokens) > 12 {
		t.Fatalf("candidates = %q, want between 2 and 12", tokens)
	}
	if !strings.HasPrefix("accommodate", tokens[0]) || !strings.HasPrefix(descriptions[0], fragmentMark) {
		t.Fatalf("first candidate = %q:%q, want a described fragment of the looked-up accommodate", tokens[0], descriptions[0])
	}
	for i, token := range tokens {
		if !strings.HasPrefix(token, "ac") || len(token) < 3 {
			t.Errorf("candidate %q does not lengthen %q", token, "ac")
		}
		// No word starting with "ac" has a fake definition.
		if d := descriptions[i]; d != "" && (!strings.HasPrefix(d, fragmentMark) || !strings.Contains(d, ", ")) {
			t.Errorf("candidate %q has description %q", token, descriptions[i])
		}
	}
}

// Whole words are described by their cached definitions, without the fragment
// mark; words the cache lacks have no description.
func TestCompletionQueryDefinitions(t *testing.T) {
	tokens, descriptions, _ := completionLinesOf(t, "Zon")
	if want := []string{"Zone", "Zones", "Zonal"}; !reflect.DeepEqual(tokens, want) {
		t.Fatalf("candidates = %q, want %q", tokens, want)
	}
	if want := []string{"n. 地带；区域", "", ""}; !reflect.DeepEqual(descriptions, want) {
		t.Fatalf("descriptions = %q, want %q", descriptions, want)
	}
}

// completion_limit caps how many candidates one Tab offers.
func TestCompletionLimit(t *testing.T) {
	for _, limit := range []int{1, 5, 30} {
		fakeCompletionLimit = limit
		tokens, _, _ := completionLinesOf(t, "a")
		fakeCompletionLimit = 12
		if len(tokens) == 0 || len(tokens) > limit {
			t.Errorf("limit %d: %d candidates %q", limit, len(tokens), tokens)
		}
	}
}

func TestShortDefinition(t *testing.T) {
	tests := []struct{ in, want string }{
		{"n. 地带；区域", "n. 地带；区域"},
		{"  n.  a\tb\nc ", "n. a b c"},
		{"+1 vt. 加", "1 vt. 加"},
		{strings.Repeat("长", 41), strings.Repeat("长", 39) + "…"},
		{strings.Repeat("长", 40), strings.Repeat("长", 40)},
	}
	for _, tt := range tests {
		if got := shortDefinition(tt.in); got != tt.want {
			t.Errorf("shortDefinition(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestCompletionRequestDetection(t *testing.T) {
	tests := []struct {
		args []string
		want bool
	}{
		{[]string{"kd", "ac", completionRequestFlag}, true},
		{[]string{"kd", completionRequestFlag}, true},
		{[]string{"kd", "hello"}, false},
		{[]string{"kd"}, false},
		{[]string{"kd", completionRequestFlag, "hello"}, false},
	}
	for _, tt := range tests {
		if got := isCompletionRequest(tt.args); got != tt.want {
			t.Errorf("isCompletionRequest(%q) = %v, want %v", tt.args, got, tt.want)
		}
	}
}

func TestWordsFlag(t *testing.T) {
	useFakeCompletionData(t, map[string]int{"zymurgy": 1})

	observation, stdout, stderr, err := observeCLI(t, context.Background(), "--words")
	if err != nil {
		t.Fatalf("error = %v, stderr = %q", err, stderr)
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	want := []string{"zymurgy\tn. 酿造学； 发酵 化学", "the\tart. 这；那", "to"}
	if len(lines) < 10000 || !reflect.DeepEqual(lines[:3], want) {
		t.Fatalf("lines start %q (%d lines), want %q: the looked-up word, then the most frequent, with cached definitions", lines[:min(3, len(lines))], len(lines), want)
	}
	if observation.query != "" {
		t.Fatalf("--words looked up %q", observation.query)
	}
}

func contains(list []string, value string) bool {
	for _, v := range list {
		if v == value {
			return true
		}
	}
	return false
}
