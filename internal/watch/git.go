package watch

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

var gitTimeout = 2 * time.Minute

// GitTags lists tags with git ls-remote.
type GitTags struct{}

func (GitTags) Tags(ctx context.Context, repo string) (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "ls-remote", "--tags", "--", repo)
	cmd.WaitDelay = time.Second // git's helpers may keep the pipes open
	cmd.Env = append(cmd.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-remote %s: %v: %s", repo, err, bytes.TrimSpace(stderr.Bytes()))
	}
	return parseLsRemote(out), nil
}

func parseLsRemote(out []byte) map[string]bool {
	tags := map[string]bool{}
	for line := range strings.Lines(string(out)) {
		_, ref, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if name, ok2 := strings.CutPrefix(ref, "refs/tags/"); ok && ok2 {
			tags[strings.TrimSuffix(name, "^{}")] = true
		}
	}
	return tags
}
