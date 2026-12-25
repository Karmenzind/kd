#compdef kd
compdef _kd kd

# kd completion for zsh, printed by `kd --completion zsh`.
# Load it from ~/.zshrc, after compinit, with:
#     source <(kd --completion zsh)

_kd() {
	local current=${words[CURRENT]}
	local typed="word=$current"
	[[ "$current" == -* ]] && typed=$current
	local -a lines flags display
	# kd gets the words before the cursor and the word being typed, marked with
	# "word=" unless it is a flag, and prints "token" or "token:description" lines. A word's
	# description is its definition; a fragment's starts with "+".
	lines=("${(@f)$(${words[1]} ${words[2,CURRENT-1]} "$typed" --generate-shell-completion 2>/dev/null)}")
	if [[ -z "${lines[1]}" ]]; then
		_files
		return
	fi

	# Return 0 when a candidate was added: zsh takes any other status as
	# "nothing found" and runs the next completer for the same Tab.
	local line token description ret=1
	for line in "${lines[@]}"; do
		token=${line%%:*}
		description=""
		[[ "$line" == *:* ]] && description=${line#*:}
		if [[ "$token" == -* ]]; then
			flags+=("$line")
		elif [[ "$description" == +* ]]; then
			# A fragment of several words: no space after it, so Tab can
			# go on from there.
			display=("$token  -- ${description#+}")
			compadd -V kd -l -S '' -d display -- "$token" && ret=0
		elif [[ -n "$description" ]]; then
			display=("$token  -- $description")
			compadd -V kd -l -d display -- "$token" && ret=0
		else
			compadd -V kd -- "$token" && ret=0
		fi
	done
	(( ${#flags} )) && _describe 'flags' flags && ret=0
	return ret
}

# Don't run the completion function when being source-ed or eval-ed.
# See https://github.com/urfave/cli/issues/1874 for discussion.
if [ "$funcstack[1]" = "_kd" ]; then
	_kd
fi
