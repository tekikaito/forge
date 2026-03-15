package runtime

import (
	"fmt"
	"os"
	"os/exec"
)

// gitClone clones source into dest. Fails if dest already exists.
func gitClone(source, dest string) error {
	if _, err := os.Stat(dest); err == nil {
		return fmt.Errorf("destination already exists: %s — remove it first or use a different name", dest)
	}

	git := exec.Command("git", "clone", "--depth=1", source, dest)
	git.Stdout = os.Stdout
	git.Stderr = os.Stderr
	if err := git.Run(); err != nil {
		return fmt.Errorf("git clone %s: %w", source, err)
	}
	return nil
}
