/*
Copyright 2026 The OpenYurt Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package fs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRenameToOtherParentKeepsDestination(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "a", "src")
	dst := filepath.Join(root, "b", "dst")
	kept := filepath.Join(dst, "kept")
	for _, dir := range []string{src, dst} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(kept, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}

	op := &FileSystemOperator{}
	if err := op.Rename(src, dst); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("Rename() error = %v, want %v", err, ErrInvalidPath)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("destination was changed by a rejected rename: %v", err)
	}
}
