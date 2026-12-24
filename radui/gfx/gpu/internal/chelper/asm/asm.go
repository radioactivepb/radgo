//go:build amd64 || arm64

// Command asm holds the source of the machine code that chelper puts into
// the helper program. It is never run: chelper's test builds it for amd64
// and arm64, takes the two functions out of the program and compares them
// with the bytes in chelper's code_*.go.
//
// Rules for the code: no symbols and no constants that the assembler would
// put behind the function, only registers, the stack and the table that
// ld.so fills in. The Go runtime isn't there.
package main

func start()
func loop()

func main() {
	start()
	loop()
}
