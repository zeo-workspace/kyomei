package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// rcloneTimeout bounds one rclone call. A backup is a few kilobytes; a call
// still running after this is a remote that will not answer.
const rcloneTimeout = 2 * time.Minute

// maxBackupObject bounds what Get reads back from a remote.
const maxBackupObject = 16 << 20

// rcloneDirNotFound is rclone's exit code for "directory not found"
// (rclone's docs, "List of exit codes").
const rcloneDirNotFound = 3

// Rclone stores small objects on any remote rclone knows -- Google Drive,
// Backblaze B2, S3, a local directory -- by running the rclone binary. kyomei
// keeps no cloud credentials of its own: they stay in rclone's configuration,
// where the operator put them with `rclone config`.
type Rclone struct {
	// Command is the rclone binary.
	Command string
}

// RcloneCommand is the rclone binary to run: KYOMEI_RCLONE when set, for an
// rclone outside PATH, else "rclone".
func RcloneCommand(getenv func(string) string) string {
	if v := getenv("KYOMEI_RCLONE"); v != "" {
		return v
	}

	return "rclone"
}

// ValidRemote refuses a remote that rclone would read as an option. The
// remote comes from the operator's own configuration, but it ends up on a
// command line.
func ValidRemote(remote string) error {
	if strings.TrimSpace(remote) == "" {
		return errors.New("platform: the backup remote is empty")
	}
	if strings.HasPrefix(remote, "-") {
		return fmt.Errorf("platform: %q is not an rclone remote (it starts with a dash)", remote)
	}

	return nil
}

func objectPath(remote, name string) string {
	return strings.TrimRight(remote, "/") + "/" + name
}

func (r *Rclone) run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, rcloneTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.Command, args...)
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		// args[0] is the rclone subcommand; the rest names the remote, which
		// the caller's error already carries.
		return nil, fmt.Errorf("platform: rclone %s: %w: %s", args[0], err, lastLine(stderr.String()))
	}

	return stdout.Bytes(), nil
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")

	return strings.TrimSpace(lines[len(lines)-1])
}

// Put stores data as name under remote, creating the directory if needed. The
// data goes through a pipe, so nothing is written to this machine's disk.
func (r *Rclone) Put(ctx context.Context, remote, name string, data []byte) error {
	if err := ValidRemote(remote); err != nil {
		return err
	}
	_, err := r.run(ctx, data, "rcat", objectPath(remote, name))

	return err
}

// List names the files directly under remote. A directory that does not exist
// yet is an empty one.
func (r *Rclone) List(ctx context.Context, remote string) ([]string, error) {
	if err := ValidRemote(remote); err != nil {
		return nil, err
	}
	out, err := r.run(ctx, nil, "lsf", "--files-only", remote)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == rcloneDirNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, line := range strings.Split(string(out), "\n") {
		if line != "" {
			names = append(names, line)
		}
	}

	return names, nil
}

// Get reads name under remote.
func (r *Rclone) Get(ctx context.Context, remote, name string) ([]byte, error) {
	if err := ValidRemote(remote); err != nil {
		return nil, err
	}
	out, err := r.run(ctx, nil, "cat", objectPath(remote, name))
	if err != nil {
		return nil, err
	}
	if len(out) > maxBackupObject {
		return nil, fmt.Errorf("platform: %s is %d bytes, not a kyomei backup", name, len(out))
	}

	return out, nil
}

// Delete removes name under remote.
func (r *Rclone) Delete(ctx context.Context, remote, name string) error {
	if err := ValidRemote(remote); err != nil {
		return err
	}
	_, err := r.run(ctx, nil, "deletefile", objectPath(remote, name))

	return err
}
