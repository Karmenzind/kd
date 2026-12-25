package main

import (
	"context"
	_ "embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Karmenzind/kd/config"
	"github.com/Karmenzind/kd/internal/cache"
	"github.com/Karmenzind/kd/internal/complete"
	"github.com/Karmenzind/kd/internal/run"
	d "github.com/Karmenzind/kd/pkg/decorate"
	"github.com/urfave/cli/v3"
)

// Shell completion uses urfave/cli's completion request: kd's completion
// scripts call kd with the words before the cursor, the word being typed and
// completionRequestFlag, and completeRoot prints one candidate per line as
// "token" or "token:description". The word being typed is sent as it is when
// it starts with "-", and after typedWordMark otherwise, even when empty.
//
// Besides flags and flag values, it completes query words (internal/complete)
// from the word list, the query history and the words of the local cache that
// start with the typed word.
// A whole word's description is its definition from the local cache, when
// the cache has it. A fragment, which stands for several words, has a
// description that starts with fragmentMark; the scripts drop the mark and
// add no space after a fragment, so the user can go on typing or press Tab
// again. Scripts of older kd versions do not send the
// word being typed unless it starts with "-", and neither mark it; for them
// completeRoot still completes flags and flag values, and offers no query
// words: without the mark it cannot tell the word being typed from a finished
// one, and would complete `kd zone <Tab>` to `kd zone zone`.

// completionCommandName names the hidden urfave/cli command that prints the
// completion scripts. Its default name, "completion", is an English word that
// `kd completion` must keep looking up, so it gets a name no query can have
// (queries start with a letter, digit or Chinese character). Users reach the
// scripts through --completion instead.
const completionCommandName = "_completion"

const completionRequestFlag = "--generate-shell-completion"

// typedWordMark starts the argument that carries the word being typed, when
// that is not a flag. It tells the word apart from the finished words before
// it, and keeps the argument from being empty: PowerShell 7.0 to 7.2 drops
// empty arguments to native commands.
const typedWordMark = "word="

// fragmentMark starts the description of a fragment candidate. Definitions and
// flag usage never start with it.
const fragmentMark = "+"

// definitionWidth is how many characters of a definition completion shows.
const definitionWidth = 40

var completionShells = []string{"bash", "zsh", "fish", "pwsh"}

// kd ships its own scripts instead of urfave/cli's, which send the word being
// typed only when it starts with "-", sort the candidates and add a space
// after every one of them.
var (
	//go:embed completion.bash
	bashCompletionScript string
	//go:embed completion.zsh
	zshCompletionScript string
	//go:embed completion.fish
	fishCompletionScript string
	//go:embed completion.ps1
	pwshCompletionScript string
)

// configureCompletionCommand replaces urfave/cli's scripts with kd's.
func configureCompletionCommand(c *cli.Command) {
	scripts := map[string]string{
		"bash": bashCompletionScript,
		"zsh":  zshCompletionScript,
		"fish": fishCompletionScript,
		"pwsh": pwshCompletionScript,
	}
	for shell, script := range scripts {
		if sub := c.Command(shell); sub != nil {
			sub.Action = func(_ context.Context, cmd *cli.Command) error {
				_, err := io.WriteString(cmd.Root().Writer, script)
				return err
			}
		}
	}
}

// flagCompletion prints the completion script for shell.
func flagCompletion(ctx context.Context, cmd *cli.Command, shell string) error {
	if !slices.Contains(completionShells, shell) {
		return fmt.Errorf("不支持的shell：%s，可选：%s", shell, strings.Join(completionShells, "/"))
	}
	completion := cmd.Root().Command(completionCommandName)
	if completion == nil {
		return fmt.Errorf("shell completion is not enabled")
	}
	script := completion.Command(shell)
	return script.Action(ctx, script)
}

// isCompletionRequest reports whether args ask for completion candidates.
// runCLI answers such requests without reading the config or opening the
// cache, because the shell runs kd on every Tab.
func isCompletionRequest(args []string) bool {
	return len(args) > 1 && args[len(args)-1] == completionRequestFlag
}

// completionValues returns the candidates for a flag that takes a value, or
// nil when token is not such a flag.
func completionValues(token string) []string {
	if !strings.HasPrefix(token, "-") {
		return nil
	}
	switch strings.TrimLeft(token, "-") {
	case "theme", "T":
		return d.Themes
	case "completion":
		return completionShells
	}
	return nil
}

// completionHistory returns how often each word was looked up. Tests replace
// it so they do not read the user's cache.
var completionHistory = func() map[string]int {
	return complete.History(run.CACHE_STAT_DIR_PATH, filepath.Join(run.CACHE_ROOT_PATH, "online_not_found"))
}

// completionDefinitions returns the cached definitions of words. Tests replace
// it so they do not read the user's cache.
var completionDefinitions = func(words []string) map[string]string {
	return cache.Definitions(filepath.Join(run.CACHE_ROOT_PATH, cache.DB_FILENAME), words)
}

// completionLimit returns completion_limit from the config file. Tests replace
// it so they do not read the user's config.
var completionLimit = config.CompletionLimit

// completionCachedWords returns the words of the local cache that start with
// prefix, queried as the user presses Tab. Tests replace it so they do not
// read the user's cache.
var completionCachedWords = func(prefix string) []string {
	return cache.Words(filepath.Join(run.CACHE_ROOT_PATH, cache.DB_FILENAME), prefix)
}

// shortDefinition fits a definition on one line of a completion menu.
func shortDefinition(s string) string {
	s = strings.TrimLeft(strings.Join(strings.Fields(s), " "), fragmentMark)
	if r := []rune(s); len(r) > definitionWidth {
		s = string(r[:definitionWidth-1]) + "…"
	}
	return s
}

// completeRoot prints completion candidates for the word being typed, the
// last of the words the script sent.
func completeRoot(ctx context.Context, cmd *cli.Command) {
	tokens := completionTokens(os.Args)
	if len(tokens) == 0 {
		return
	}
	out := cmd.Root().Writer
	last, marked := strings.CutPrefix(tokens[len(tokens)-1], typedWordMark)
	inQuery := false // whether a query word comes before the last word
	afterValueFlag := false
	for i := 0; i < len(tokens)-1; i++ {
		if !strings.HasPrefix(tokens[i], "-") {
			// The first query word ends flag parsing (StopOnNthArg), so
			// nothing after it is a flag.
			inQuery = true
			break
		}
		if completionValues(tokens[i]) != nil {
			if i == len(tokens)-2 {
				afterValueFlag = true
			}
			i++ // skip the flag's value
		}
	}
	switch {
	case !marked && !strings.HasPrefix(last, "-"):
		// A finished word from a script of an older kd version, which does
		// not send the word being typed: there is nothing to complete.
		return
	case inQuery && strings.HasPrefix(last, "-"):
		return
	case !inQuery && afterValueFlag:
		for _, v := range completionValues(tokens[len(tokens)-2]) {
			if strings.HasPrefix(v, last) {
				fmt.Fprintln(out, v)
			}
		}
	case !inQuery && completionValues(last) != nil:
		// A script of an older kd version sends a value flag without the
		// empty word after it.
		for _, v := range completionValues(last) {
			fmt.Fprintln(out, v)
		}
	case strings.HasPrefix(last, "-"):
		cli.DefaultCompleteWithFlags(ctx, cmd)
	default:
		var cached []string
		if lower := strings.ToLower(last); complete.IsWord(lower) {
			cached = completionCachedWords(lower)
		}
		candidates := complete.Candidates(last, completionHistory(), cached, completionLimit())
		var words []string
		for _, c := range candidates {
			if !c.Fragment() {
				words = append(words, strings.ToLower(c.Text))
			}
		}
		defs := completionDefinitions(words)
		for _, c := range candidates {
			switch def := defs[strings.ToLower(c.Text)]; {
			case c.Fragment():
				fmt.Fprintf(out, "%s:%s%s\n", c.Text, fragmentMark, c.Description())
			case def != "":
				fmt.Fprintf(out, "%s:%s\n", c.Text, shortDefinition(def))
			default:
				fmt.Fprintln(out, c.Text)
			}
		}
	}
}

// wordsChunk is how many words flagWords looks up and writes at a time, so
// fzf can show the first ones before the cache has been read for all.
const wordsChunk = 500

// flagWords prints every word query completion knows of, most likely first,
// for tools such as fzf: one word per line, followed by a tab and its cached
// definition when the local cache has one.
func flagWords(_ context.Context, cmd *cli.Command, _ bool) error {
	words := complete.AllWords(completionHistory())
	for start := 0; start < len(words); start += wordsChunk {
		chunk := words[start:min(start+wordsChunk, len(words))]
		defs := completionDefinitions(chunk)
		var b strings.Builder
		for _, w := range chunk {
			b.WriteString(w)
			if def := defs[w]; def != "" {
				b.WriteByte('\t')
				b.WriteString(shortDefinition(def))
			}
			b.WriteByte('\n')
		}
		if _, err := io.WriteString(cmd.Root().Writer, b.String()); err != nil {
			// fzf closes the pipe once a word is picked: stop quietly.
			return nil
		}
	}
	return nil
}

// completionTokens returns the arguments between the program name and the
// completion request flag.
func completionTokens(args []string) []string {
	if len(args) < 2 {
		return nil
	}
	tokens := args[1:]
	if n := len(tokens); tokens[n-1] == completionRequestFlag {
		tokens = tokens[:n-1]
	}
	return tokens
}
