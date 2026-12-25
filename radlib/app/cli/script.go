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
// paths, whatever the directive (in --flag=value, paths for the value if
// the directive allows them).
//
// The program gets the words without their quotes and backslashes, up
// to the cursor. Variables in them are not expanded. To run the program,
// a leading ~/ or $VAR/ in its own name is.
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

# Set REPLY to the word $1 as the program would get it, without quotes
# and backslashes, and _IDENT_quote to the quote still open at its end.
# Nothing is expanded or evaluated.
_IDENT_cli_unquote() {
	local s=$1 c i
	REPLY=$s
	_IDENT_quote=
	[[ $s == *[\'\"\\]* ]] || return 0
	REPLY=
	for ((i = 0; i < ${#s}; i++)); do
		c=${s:i:1}
		if [[ $_IDENT_quote == "'" ]]; then
			if [[ $c == "'" ]]; then _IDENT_quote=; else REPLY=$REPLY$c; fi
		elif [[ $c == \\ ]]; then
			i=$((i + 1))
			c=${s:i:1}
			# In double quotes a backslash stays unless it escapes.
			if [[ -n $_IDENT_quote ]]; then
				case $c in '$' | '` + "`" + `' | '"' | \\) ;; *) REPLY=$REPLY\\ ;; esac
			fi
			REPLY=$REPLY$c
		elif [[ $c == '"' ]]; then
			if [[ -n $_IDENT_quote ]]; then _IDENT_quote=; else _IDENT_quote='"'; fi
		elif [[ $c == "'" && -z $_IDENT_quote ]]; then
			_IDENT_quote="'"
		else
			REPLY=$REPLY$c
		fi
	done
}

# Set REPLY to $1 written for the inside of the open quote $2.
_IDENT_cli_inquote() {
	local c i
	REPLY=
	for ((i = 0; i < ${#1}; i++)); do
		c=${1:i:1}
		if [[ $2 == "'" ]]; then
			[[ $c == "'" ]] && c="'\\''"
		else
			case $c in
			'$' | '` + "`" + `' | '"' | \\) c=\\$c ;;
			# History expansion reaches into double quotes: leave them.
			'!') c='"\!"' ;;
			esac
		fi
		REPLY=$REPLY$c
	done
}

_IDENT_cli_complete() {
	# $2 is the text bash replaces: the end of the word at the cursor.
	local cword=$COMP_CWORD word=$2 i w out body line pre c d directive
	local text=${COMP_LINE:0:COMP_POINT} pos=0 joined last prog quote REPLY _IDENT_quote
	local var='^[$][{]?([A-Za-z_][A-Za-z0-9_]*)[}]?/(.*)$'
	local -a args cands
	args=()
	cands=()
	# COMP_WORDBREAKS splits "--flag=value" and "host:port" into several
	# words. Join the words that touch in the command line back into one,
	# as the program sees them.
	for ((i = 0; i <= cword; i++)); do
		w=${COMP_WORDS[i]}
		joined=1
		while [[ $pos -lt ${#text} && ${text:pos:1} == [[:space:]] ]]; do
			pos=$((pos + 1))
			joined=0
		done
		pos=$((pos + ${#w}))
		if [[ $i -eq 0 ]]; then
			continue
		fi
		if [[ $i -gt 1 && $joined -eq 1 ]]; then
			args[${#args[@]}-1]="${args[${#args[@]}-1]}$w"
		else
			args[${#args[@]}]=$w
		fi
	done
	# The word to complete ends at the cursor.
	last=$((${#args[@]} - 1))
	w=${args[last]}
	i=$((pos - ${#text}))
	if ((i > 0 && i <= ${#w})); then
		args[last]=${w:0:${#w}-i}
	fi
	# Candidates are for the whole word, but bash replaces only $2: what
	# stands before it (up to a ":", "=" or quote) stays on the line.
	w=${args[last]}
	pre=
	[[ $w == *"$word" ]] && pre=${w%"$word"}
	_IDENT_cli_unquote "$pre"
	pre=$REPLY
	quote=$_IDENT_quote
	for ((i = 0; i <= last; i++)); do
		_IDENT_cli_unquote "${args[i]}"
		args[i]=$REPLY
	done
	_IDENT_cli_unquote "$word"
	word=$REPLY
	# A program typed as ~/bin/NAME or $HOME/bin/NAME: expand that much,
	# and only that much.
	_IDENT_cli_unquote "${COMP_WORDS[0]}"
	prog=$REPLY
	if [[ $prog == '~/'* ]]; then
		prog=$HOME/${prog#??}
	elif [[ $prog =~ $var ]]; then
		d=${BASH_REMATCH[1]}
		prog=${!d}/${BASH_REMATCH[2]}
	fi
	out=$("$prog" __complete "${args[@]}" 2>/dev/null) || return 0
	# The last line is the directive; the lines before are candidates.
	directive=${out##*$'\n'}
	directive=${directive#:}
	[[ $directive == *[!0-9]* || -z $directive ]] && directive=0
	body=
	[[ $out == *$'\n'* ]] && body=${out%$'\n'*}
	if [[ -n $body ]]; then
		while IFS= read -r line; do
			c=${line%%$'\t'*}
			if [[ -n $pre ]]; then
				[[ $c == "$pre"* ]] || continue
				c=${c#"$pre"}
			fi
			if [[ -n $quote ]]; then
				_IDENT_cli_inquote "$c" "$quote"
				c=$REPLY
			elif [[ -n $c ]]; then
				printf -v c '%q' "$c"
			fi
			cands[${#cands[@]}]=$c
		done <<<"$body"
	fi
	COMPREPLY=()
	if (( directive & 8 )); then
		if compopt -o filenames 2>/dev/null; then
			while IFS= read -r d; do
				[[ -n $d ]] && COMPREPLY[${#COMPREPLY[@]}]=$d
			done <<<"$(compgen -d -- "$word")"
		else
			while IFS= read -r d; do
				[[ -n $d ]] && printf -v d '%q' "$d" && COMPREPLY[${#COMPREPLY[@]}]=$d
			done <<<"$(compgen -d -- "$word")"
		fi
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
	local -a args lines descs
	local out line value directive prog=${(Q)words[1]}
	args=("${(@Q)words[2,CURRENT]}")
	# The word at the cursor may have an open quote; PREFIX is the text
	# up to the cursor without it.
	if [[ $compstate[quote] == "'" ]]; then
		args[-1]=$PREFIX
	else
		args[-1]=${(Q)PREFIX}
	fi
	# A program typed as ~/bin/NAME or $HOME/bin/NAME: expand that much,
	# and only that much.
	if [[ $prog == '~/'* ]]; then
		prog=$HOME/${prog#??}
	elif [[ $prog =~ '^[$][{]?([A-Za-z_][A-Za-z0-9_]*)[}]?/(.*)$' ]]; then
		prog=${(P)match[1]}/$match[2]
	fi
	out=$("$prog" __complete "${args[@]}" 2>/dev/null) || return 1
	# The last line is the directive; the lines before are candidates.
	lines=("${(@f)out}")
	directive=${lines[-1]#:}
	[[ $directive == <-> ]] || directive=0
	lines=("${(@)lines[1,-2]}")
	for line in "${lines[@]}"; do
		[[ -z $line ]] && continue
		value=${line%%$'\t'*}
		# _describe reads "\" as an escape and ":" as the description.
		value=${value//\\/\\\\}
		value=${value//:/\\:}
		if [[ $line == *$'\t'* ]]; then
			descs+=("$value:${line#*$'\t'}")
		else
			descs+=("$value")
		fi
	done
	if (( directive & 12 )) || (( ! ${#descs} && ! (directive & 2) )); then
		# File names: in --flag=value complete only the value.
		[[ $PREFIX == -*=* ]] && compset -P 1 '*='
		if (( directive & 8 )); then
			_files -/
		else
			_files
		fi
		return
	fi
	if (( ${#descs} )); then
		if (( directive & 1 )); then
			_describe -t values 'values' descs -S ''
		else
			_describe -t values 'values' descs
		fi
	fi
}
if (( $+functions[compdef] )); then
	compdef _IDENT_cli_complete NAME
fi
`

const fishScript = `# fish completion for NAME (radgo app/cli). Load with: NAME completion fish | source
function __IDENT_cli_files
	# File names; in --flag=value complete only the value.
	set -l cur $argv[2]
	set -l pre ''
	if string match -q -- '-*=*' $cur
		set pre (string replace -r '=.*' '=' -- $cur)
		set cur (string replace -r '^[^=]*=' '' -- $cur)
	end
	if test $argv[1] = dirs
		for p in (__fish_complete_directories $cur)
			printf '%s%s\n' $pre $p
		end
	else
		for p in (__fish_complete_path $cur)
			printf '%s%s\n' $pre $p
		end
	end
end
function __IDENT_cli_complete
	set -l words (commandline -opc)
	# The word at the cursor comes as typed: take off quotes and
	# backslashes.
	set -l cur (commandline -ct | string unescape)
	test (count $cur) -eq 1; or set cur ''
	# A program typed as ~/bin/NAME or $HOME/bin/NAME: expand that much,
	# and only that much.
	set -l prog $words[1]
	if string match -q -- '~/*' $prog
		set prog $HOME/(string sub -s 3 -- $prog)
	else if set -l m (string match -r '^[$][{]?([A-Za-z_][A-Za-z0-9_]*)[}]?/(.*)$' -- $prog)
		set -l var $m[2]
		set prog "$$var"/$m[3]
	end
	set -l lines ($prog __complete $words[2..-1] $cur 2>/dev/null)
	test (count $lines) -gt 0; or return
	# The last line is the directive; the lines before are candidates.
	set -l directive (string sub -s 2 -- $lines[-1])
	string match -qr '^[0-9]+$' -- $directive; or set directive 0
	set -e lines[-1]
	if test (math "floor($directive / 8) % 2") -ne 0
		__IDENT_cli_files dirs $cur
	else if test (math "floor($directive / 4) % 2") -ne 0
		__IDENT_cli_files files $cur
	else if test (count $lines) -gt 0
		printf '%s\n' $lines
	else if test (math "floor($directive / 2) % 2") -eq 0
		__IDENT_cli_files files $cur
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
	# The word at the cursor may come with quotes and backticks: the
	# parser has it without them.
	$word = $wordToComplete
	foreach ($e in $elems) {
		if ($word -ne '' -and $e.Extent.EndOffset -eq $cursorPosition -and ($e -is [System.Management.Automation.Language.StringConstantExpressionAst] -or $e -is [System.Management.Automation.Language.ExpandableStringExpressionAst])) { $word = $e.Value }
	}
	$words += 'w' + $word
	# Read the program's UTF-8 output as UTF-8, not the OEM code page.
	$enc = $null
	try { $enc = [Console]::OutputEncoding; [Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false) } catch {}
	try { $out = @(& $prog @words 2>$null) } finally { if ($enc) { try { [Console]::OutputEncoding = $enc } catch {} } }
	# In --flag=value with no candidates, complete the value as a path;
	# PowerShell would look for a file named like the whole word.
	if ($out.Count -eq 1 -and $word -match '^(-[^=]*=)(.*)$') {
		$flag = $Matches[1]
		$value = $Matches[2]
		$d = 0
		if (-not [int]::TryParse($out[0].TrimStart(':'), [ref]$d)) { return }
		if (($d -band 12) -eq 0 -and ($d -band 2) -ne 0) { return }
		foreach ($r in [System.Management.Automation.CompletionCompleters]::CompleteFilename($value)) {
			if (($d -band 8) -and $r.ResultType -ne 'ProviderContainer') { continue }
			[System.Management.Automation.CompletionResult]::new($flag + $r.CompletionText, $r.ListItemText, 'ParameterValue', $r.ToolTip)
		}
		return
	}
	if ($out.Count -lt 2) { return }
	# The last line is the directive; the lines before are candidates.
	foreach ($line in $out[0..($out.Count - 2)]) {
		$parts = $line.Split([char]9, 2)
		$value = $parts[0]
		$desc = $value
		if ($parts.Count -gt 1 -and $parts[1] -ne '') { $desc = $parts[1] }
		$text = $value
		if ($value -notmatch '^[\w./:=+-]+$') {
			# Single quotes, with every kind of single quote doubled.
			$text = "'" + [regex]::Replace($value, "['\u2018\u2019\u201A\u201B]", '$0$0') + "'"
		}
		[System.Management.Automation.CompletionResult]::new($text, $value, 'ParameterValue', $desc)
	}
}
Register-ArgumentCompleter -Native -CommandName @('NAME', 'NAME.exe') -ScriptBlock $__IDENT_cli_complete
`
