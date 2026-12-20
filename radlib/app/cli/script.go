package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// Shell names a shell that [Script] writes completion for.
type Shell string

// The shells Script supports.
const (
	Bash       Shell = "bash"
	Zsh        Shell = "zsh"
	Fish       Shell = "fish"
	PowerShell Shell = "powershell"
)

var nameRule = regexp.MustCompile(`^[A-Za-z0-9._+-]+$`)

// Script writes the completion script for the program called name to w.
// The script calls the program back as "name __complete <words>" on each
// Tab ([Run] answers it) and reads the candidates into arrays: it never
// evaluates them, so a candidate or file name such as $(rm -rf ~) is only
// text. name must match [A-Za-z0-9._+-]+.
//
// What each shell honours: bash 3.2 and later (macOS /bin/bash) lists
// candidates and falls back to file names; NoSpace and NoFiles need bash
// 4 (compopt). zsh shows descriptions and honours every directive. fish
// shows descriptions; it decides spaces itself. PowerShell 5.1 and 7
// register both name and name.exe; with no candidates PowerShell offers
// paths, whatever the directive. Words are passed to the program as the
// shell holds them: bash passes quotes as typed.
func Script(w io.Writer, sh Shell, name string) error {
	if !nameRule.MatchString(name) {
		return fmt.Errorf("cli: program name %q not usable in a completion script", name)
	}
	var t string
	switch sh {
	case Bash:
		t = bashScript
	case Zsh:
		t = zshScript
	case Fish:
		t = fishScript
	case PowerShell:
		t = psScript
	default:
		return fmt.Errorf("cli: unknown shell %q", sh)
	}
	id := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '_'
	}, name)
	_, err := io.WriteString(w, strings.NewReplacer("NAME", name, "IDENT", id).Replace(t))
	return err
}

// CompletionCommand returns a "completion" command that prints the
// script for the shell given as its argument. Add it to the root's
// Commands.
func CompletionCommand() *Command {
	return &Command{
		Name:  "completion",
		Short: "Print a shell completion script",
		Usage: "bash|zsh|fish|powershell",
		Long: `Print the script that makes the shell complete this program's commands, flags and arguments. To load it in the current shell:

  bash:        source <(<program> completion bash)
  bash 3.2:    eval "$(<program> completion bash)"
  zsh:         source <(<program> completion zsh)
  fish:        <program> completion fish | source
  PowerShell:  <program> completion powershell | Out-String | Invoke-Expression

To load it in every new shell, add that line to the shell's startup file (~/.bashrc, ~/.zshrc, ~/.config/fish/config.fish, or $PROFILE).`,
		Args: ExactArgs(1),
		Complete: func(_ context.Context, args []string, prefix string) ([]Completion, Directive) {
			var c []Completion
			if len(args) == 0 {
				for _, s := range []Shell{Bash, Zsh, Fish, PowerShell} {
					if strings.HasPrefix(string(s), prefix) {
						c = append(c, Completion{Value: string(s)})
					}
				}
			}
			return c, NoFiles
		},
		Exec: func(ctx context.Context, args []string) error {
			o, ok := ctx.Value(runKey{}).(*opts)
			if !ok {
				return errors.New("cli: the completion command must be run by Run")
			}
			return Script(o.Stdout, Shell(strings.ToLower(args[0])), o.name)
		},
	}
}

const bashScript = `# bash completion for NAME (radgo app/cli). Load with: source <(NAME completion bash)
# or, in bash 3.2 (macOS /bin/bash): eval "$(NAME completion bash)"
_IDENT_cli_complete() {
	local cword=$COMP_CWORD cur=${COMP_WORDS[COMP_CWORD]} i w prev= out line pre c d directive=0
	local -a args cands
	args=()
	cands=()
	# Join "--flag" "=" "value" back into one word, as the program sees it.
	for ((i = 1; i <= cword; i++)); do
		w=${COMP_WORDS[i]}
		if [[ ${#args[@]} -gt 0 && ( $w == "=" || $prev == "=" ) ]]; then
			args[${#args[@]}-1]="${args[${#args[@]}-1]}$w"
		else
			args[${#args[@]}]=$w
		fi
		prev=$w
	done
	if [[ $cur == "=" ]]; then
		cur=
	fi
	pre=${args[${#args[@]}-1]}
	pre=${pre%"$cur"}
	out=$("${COMP_WORDS[0]}" __complete "${args[@]}" 2>/dev/null) || return 0
	while IFS= read -r line; do
		case $line in
		'') ;;
		:*) directive=${line#:} ;;
		*)
			c=${line%%$'\t'*}
			c=${c#"$pre"}
			printf -v c '%q' "$c"
			cands[${#cands[@]}]=$c
			;;
		esac
	done <<<"$out"
	COMPREPLY=()
	if (( directive & 8 )); then
		while IFS= read -r d; do
			[[ -n $d ]] && COMPREPLY[${#COMPREPLY[@]}]=$d
		done <<<"$(compgen -d -- "$cur")"
		return 0
	fi
	if (( directive & 4 )); then
		return 0 # -o default offers file names
	fi
	if type compopt >/dev/null 2>&1; then
		(( directive & 1 )) && compopt -o nospace 2>/dev/null
		(( directive & 2 )) && compopt +o default 2>/dev/null
	fi
	if [[ ${#cands[@]} -gt 0 ]]; then
		COMPREPLY=("${cands[@]}")
	fi
	return 0
}
complete -o default -F _IDENT_cli_complete NAME
`

const zshScript = `#compdef NAME
# zsh completion for NAME (radgo app/cli). Load with: source <(NAME completion zsh)
_IDENT_cli_complete() {
	local -a args descs
	local out line value directive=0
	args=("${(@Q)words[2,CURRENT]}")
	out=$("${(Q)words[1]}" __complete "${args[@]}" 2>/dev/null) || return 1
	for line in "${(@f)out}"; do
		case $line in
		'') ;;
		:*) directive=${line#:} ;;
		*)
			value=${line%%$'\t'*}
			value=${value//:/\\:}
			if [[ $line == *$'\t'* ]]; then
				descs+=("$value:${line#*$'\t'}")
			else
				descs+=("$value")
			fi
			;;
		esac
	done
	if (( directive & 8 )); then
		_files -/
		return
	fi
	if (( directive & 4 )); then
		_files
		return
	fi
	if (( ${#descs} )); then
		if (( directive & 1 )); then
			_describe -t values 'values' descs -S ''
		else
			_describe -t values 'values' descs
		fi
	elif (( ! (directive & 2) )); then
		_files
	fi
}
if (( $+functions[compdef] )); then
	compdef _IDENT_cli_complete NAME
fi
`

const fishScript = `# fish completion for NAME (radgo app/cli). Load with: NAME completion fish | source
function __IDENT_cli_complete
	set -l words (commandline -opc)
	set -l cur (commandline -ct)
	set -l directive 0
	set -l cands
	for line in ($words[1] __complete $words[2..-1] $cur 2>/dev/null)
		if string match -q -- ':*' $line
			set directive (string sub -s 2 -- $line)
		else
			set -a cands $line
		end
	end
	if test (math "floor($directive / 8) % 2") -ne 0
		__fish_complete_directories $cur
		return
	end
	if test (math "floor($directive / 4) % 2") -ne 0
		__fish_complete_path $cur
		return
	end
	if test (count $cands) -gt 0
		printf '%s\n' $cands
	else if test (math "floor($directive / 2) % 2") -eq 0
		__fish_complete_path $cur
	end
end
complete -c NAME -f -a '(__IDENT_cli_complete)'
`

const psScript = `# PowerShell completion for NAME (radgo app/cli).
# Load with: NAME completion powershell | Out-String | Invoke-Expression
$__IDENT_cli_complete = {
	param($wordToComplete, $commandAst, $cursorPosition)
	$elems = $commandAst.CommandElements
	$prog = $elems[0]
	if ($prog -is [System.Management.Automation.Language.StringConstantExpressionAst]) { $prog = $prog.Value } else { $prog = $prog.Extent.Text }
	# Each word goes with a leading "w", so that an empty word survives.
	$words = @('__completew')
	for ($i = 1; $i -lt $elems.Count; $i++) {
		$e = $elems[$i]
		if ($e.Extent.EndOffset -ge $cursorPosition) { break }
		if ($e -is [System.Management.Automation.Language.StringConstantExpressionAst]) { $words += 'w' + $e.Value } else { $words += 'w' + $e.Extent.Text }
	}
	$words += 'w' + $wordToComplete
	$out = & $prog @words 2>$null
	$directive = 0
	foreach ($line in $out) {
		if ($line.StartsWith(':')) { $directive = [int]$line.Substring(1); continue }
		$parts = $line.Split([char]9, 2)
		$value = $parts[0]
		$desc = $value
		if ($parts.Count -gt 1 -and $parts[1] -ne '') { $desc = $parts[1] }
		$text = $value
		if ($value -match '[\s''"` + "`" + `$(){}@;,&|<>#]') { $text = "'" + $value.Replace("'", "''") + "'" }
		[System.Management.Automation.CompletionResult]::new($text, $value, 'ParameterValue', $desc)
	}
}
Register-ArgumentCompleter -Native -CommandName @('NAME', 'NAME.exe') -ScriptBlock $__IDENT_cli_complete
`
