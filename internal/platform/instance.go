package platform

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path/filepath"
)

// InstanceID answers this machine's identity as a coordinator, creating it on
// first use: 16 random bytes in hex, kept in a file of its own. It names the
// holder of the renewal baton, so it must survive a restart -- a coordinator
// that crashed takes its own baton back at once -- and must NOT travel with
// the vault: a vault restored on another machine is another holder, which
// waits for the first one's lease to end.
func InstanceID(path string) (string, error) {
	raw, err := ReadFileIfRegular(path)
	if err != nil {
		return "", err
	}
	if raw != nil {
		id := string(bytes.TrimSpace(raw))
		if decoded, err := hex.DecodeString(id); err != nil || len(decoded) != 16 {
			return "", fmt.Errorf("platform: %s does not hold an instance id; remove it to make a new one", path)
		}

		return id, nil
	}
	fresh := make([]byte, 16)
	if _, err := rand.Read(fresh); err != nil {
		return "", fmt.Errorf("platform: generating an instance id: %w", err)
	}
	if err := EnsurePrivateDir(filepath.Dir(path)); err != nil {
		return "", err
	}
	id := hex.EncodeToString(fresh)

	return id, WriteFileAtomic(path, []byte(id+"\n"), 0o600)
}
