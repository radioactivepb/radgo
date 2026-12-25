// Package cli runs a tree of commands whose flags are standard
// flag.FlagSets, with generated help and environment variable fallbacks.
//
// A program describes its commands as a tree of [Command] values. Each
// command's flags are a [flag.FlagSet] that the program builds as usual,
// with String, Var, Func, TextVar or any [flag.Value]. [Run] finds the
// command the arguments name, parses its flags with the set's own Parse,
// checks the positional arguments and calls the command's Exec. [Main]
// does the same for os.Args and exits with a status code.
//
// # Flag syntax
//
// Every flag is defined and parsed by the flag package: cli never sets a
// flag value itself except through FlagSet.Set for environment fallbacks.
// flag already reads -name, --name, -name=value and -name value. With the
// default [GNU] syntax cli adds two things around FlagSet.Parse:
//
//   - Grouped short flags. A token such as -abc (one dash, more than one
//     letter) that is not itself a flag name, and whose letters are
//     one-letter flags, is passed to Parse as -a -b -c. The first letter
//     that takes a value gets the rest of the token, as in getopt: -ofile
//     is -o=file and -Dkey=value is -D=key=value. A token cli cannot
//     expand goes to Parse unchanged, which reads -o=file itself and
//     reports the rest.
//   - Flags after positional arguments. flag stops at the first argument
//     that is not a flag; cli takes that argument and calls Parse again on
//     what follows, until "--" or the end.
//
// To tell whether a flag takes the next argument as its value, cli asks
// the flag itself (the IsBoolFlag method flag uses), so it always agrees
// with flag. With [GoFlag] syntax, Run is exactly FlagSet.Parse plus
// subcommand dispatch.
//
// A short alias is a second name for the same variable (Func flags have
// no aliases, since functions cannot be compared):
//
//	fs.BoolVar(&verbose, "v", false, "print more")
//	fs.BoolVar(&verbose, "verbose", false, "print more")
//
// Help shows names that share a value on one line, as -v, --verbose.
//
// # Changes to the caller's flag sets
//
// Run changes the FlagSets it parses: it calls Init with
// flag.ContinueOnError, sends their output to io.Discard and replaces
// Usage, so that cli prints its own errors and help. It adds each flag of
// a command's Global set to the flag set of that command and of every
// command below it, once, unless that set already has a flag of that
// name. The added flag's Value sets the global's own Value; it also has
// Get, which returns the global Value's Get when it has one. With [Options].Version set it adds a
// "version" flag to the root's set. A FlagSet remembers which flags were
// set, so to run a tree more than once (a REPL), build it again for each
// run.
//
// # Environment fallbacks
//
// With [Options].EnvPrefix "MYAPP", a flag named output-dir that is not
// set on the command line is read from MYAPP_OUTPUT_DIR (letters upper
// case, '-' and '.' as '_'), through FlagSet.Set, so it counts as set. An
// empty variable counts as unset. Names that share a value are read
// once. Help shows the variable after each flag.
//
// # Help and errors
//
// -h, --help and "help <command>" print help, made from the tree and
// flag.VisitAll, to Stdout; Run then returns [flag.ErrHelp]. Help is
// wrapped to the terminal width, at most 100 cells, or to 80 when the
// output is not a terminal. A bad flag, an unknown command or a wrong
// number of arguments is printed to Stderr with a hint, and Run returns a
// [*UsageError]. An unknown command gets "did you mean" for names within
// two edits. Errors from Exec are returned as they are, not printed.
//
// Exit codes from Main: 0 on success and for help, 1 for an error from
// Exec, 2 for a usage error, 130 when the program was interrupted
// (SIGINT, Ctrl+C), on every system.
//
// # Shell completion
//
// [Script] writes a completion script for bash, zsh, fish or PowerShell,
// and [CompletionCommand] is a ready "completion <shell>" command that
// prints it. The scripts call the program back on each Tab as
// "<name> __complete <words...> <current word>", which [Run] answers from
// the tree through [Complete]: command names, flag names, flag values
// from a value's [Completer] (such as [Choice]), and positional arguments
// from [Command].Complete. Exec is never run for completion.
//
// # REPLs
//
// [Split] cuts a line into words with shell-like quoting, so a loop of
// line reading, Split and Run gives a REPL with the same commands the
// program uses for os.Args. Build the tree again for each line: a
// flag.FlagSet keeps the values set by the last line.
//
// # Status
//
// Experimental: new in 0.3 (radgo #16), and no app uses it yet. Flag
// parsing is checked against the flag package and getopt_long, [Split]
// against dash and bash, and completion at real prompts of bash 5.2 and
// 3.2, zsh 5.9, fish 3.7 and PowerShell 7.4 on Linux. Not checked:
// completion in Windows PowerShell 5.1, and the scripts of 0.7 on Windows
// and macOS. Help output may change.
package cli
