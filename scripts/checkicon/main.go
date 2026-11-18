// Command checkicon verifies that the UI embedded icon matches icon.png in the release root.
package main

import (
	"bytes"
	"fmt"
	"os"
)

const (
	rootIcon = "icon.png"
	uiIcon   = "internal/ui/assets/app-icon.png"
)

func main() {
	root, err := os.ReadFile(rootIcon)
	if err != nil {
		fail(fmt.Errorf("read %s: %w", rootIcon, err))
	}
	embedded, err := os.ReadFile(uiIcon)
	if err != nil {
		fail(fmt.Errorf("read %s: %w", uiIcon, err))
	}
	if !bytes.Equal(root, embedded) {
		fail(fmt.Errorf("%s does not match %s; copy the updated icon over after changing it", uiIcon, rootIcon))
	}
	fmt.Printf("%s matches %s\n", uiIcon, rootIcon)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "checkicon:", err)
	os.Exit(1)
}
