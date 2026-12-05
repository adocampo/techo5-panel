// Command memhog is the prototype's second wasm add-on: it shows what the sandbox keeps in.
// It tries to open a file it was never given (there is no filesystem the host did not preopen),
// then to grow past its memory cap. The open must fail; the growth must trap, and the host must
// see the add-on die on its own and say so — the daemon and the other add-ons untouched.
package main

import (
	"fmt"
	"os"
)

func main() {
	if _, err := os.Open("/etc/passwd"); err == nil {
		fmt.Fprintln(os.Stderr, "memhog: opened /etc/passwd — the sandbox let it out")
		os.Exit(1)
	} else {
		fmt.Fprintf(os.Stderr, "memhog: /etc/passwd is refused (%v), as it should be\n", err)
	}
	fmt.Fprintln(os.Stderr, "memhog: trying to grow past the cap now")
	b := make([]byte, 100<<20) // 100 MB into a 20 MB module
	b[0] = 1
	fmt.Fprintln(os.Stderr, "memhog: allocated", len(b), "bytes — the cap did not hold")
	os.Exit(1)
}
