# kd completion for fish, printed by `kd --completion fish`.
# Load it, always current, by running once:
#     echo 'kd --completion fish | source' > ~/.config/fish/completions/kd.fish

function __kd_perform_completion
    set -l args (commandline -opc)
    set -l current (commandline -ct)
    # kd gets the words before the cursor and the word being typed, marked with
    # "word=" unless it is a flag, and prints "token" or "token:description" lines. A word's
    # description is its definition; a fragment's starts with "+".
    set -l typed "word=$current"
    if string match -q -- '-*' "$current"
        set typed "$current"
    end
    for line in ($args[1] $args[2..-1] "$typed" --generate-shell-completion 2>/dev/null)
        set -l parts (string split -m 1 ":" -- "$line")
        if test -z "$parts[1]"
            continue
        else if test (count $parts) -eq 2
            # fish adds a space after a fragment of several words chosen
            # from the list; there is no way to stop it for one candidate.
            if not string match -q -- '-*' "$parts[1]"
                set parts[2] (string replace -r '^\+' '' -- "$parts[2]")
            end
            printf "%s\t%s\n" "$parts[1]" "$parts[2]"
        else
            printf "%s\n" "$parts[1]"
        end
    end
end

# Clear existing completions for kd
complete -c kd -e
# Register completion function; -k keeps kd's order, most likely first.
complete -c kd -f -k -a '(__kd_perform_completion)'
