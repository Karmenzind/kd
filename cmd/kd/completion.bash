# kd completion for bash, printed by `kd --completion bash`.
# Load it from ~/.bashrc with:
#     source <(kd --completion bash)

# Uses bash-completion's helpers when they are loaded (newer and older
# versions name them differently), and bash's own COMP_WORDS otherwise.
__kd_init_completion() {
  COMPREPLY=()
  if declare -F _comp_initialize >/dev/null 2>&1; then
    _comp_initialize "$@"
  elif declare -F _get_comp_words_by_ref >/dev/null 2>&1; then
    _get_comp_words_by_ref "$@" cur prev words cword
  else
    words=("${COMP_WORDS[@]}")
    cword=${COMP_CWORD}
    cur=${COMP_WORDS[COMP_CWORD]}
  fi
}

__kd_bash_autocomplete() {
  local cur prev words cword
  __kd_init_completion -n "=:" || return

  # kd gets the words before the cursor and the word being typed, marked with
  # "word=" unless it is a flag, and prints "token" or "token:description" lines. A word's
  # description is its definition; a fragment's starts with "+".
  local -a tokens=() descriptions=()
  local line token description longest=0 fragment=0 typed="word=${cur}"
  [[ "${cur}" == -* ]] && typed="${cur}"
  while IFS= read -r line; do
    token="${line%%:*}"
    description=""
    [[ "${line}" == *:* ]] && description="${line#*:}"
    [[ -z "${token}" || "${token}" != "${cur}"* ]] && continue
    if [[ "${token}" != -* && "${description}" == +* ]]; then
      description="${description#+}"
      (( ${#tokens[@]} == 0 )) && fragment=1
    fi
    tokens+=("${token}")
    descriptions+=("${description}")
    (( ${#token} > longest )) && longest=${#token}
  done < <("${words[0]}" "${words[@]:1:cword-1}" "${typed}" --generate-shell-completion 2>/dev/null)

  # Keep kd's order, most likely first (Bash 4.4+).
  compopt -o nosort 2>/dev/null
  # No space after a fragment of several words, so Tab can go on from there.
  if (( ${#tokens[@]} == 1 && fragment )); then
    compopt -o nospace 2>/dev/null
  fi

  # COMP_TYPE=63 means Bash is listing matches (usually on the second Tab).
  if [[ "${COMP_TYPE:-}" == "63" && ${#tokens[@]} -gt 1 ]]; then
    local i
    COMPREPLY=()
    for i in "${!tokens[@]}"; do
      if [[ -n "${descriptions[i]}" ]]; then
        COMPREPLY+=("$(printf '%-*s' "${longest}" "${tokens[i]}")  -- ${descriptions[i]}")
      else
        COMPREPLY+=("${tokens[i]}")
      fi
    done
  else
    COMPREPLY=("${tokens[@]}")
  fi
  return 0
}

complete -o bashdefault -o default -F __kd_bash_autocomplete kd
