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

package file

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestFileExists(t *testing.T) {
	tempDir := t.TempDir()
	existingFile := filepath.Join(tempDir, "test.txt")
	err := os.WriteFile(existingFile, []byte("content"), 0600)
	if err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}

	tests := []struct {
		name     string
		filename string
		want     bool
		wantErr  bool
	}{
		{
			name:     "file exists",
			filename: existingFile,
			want:     true,
			wantErr:  false,
		},
		{
			name:     "file does not exist",
			filename: filepath.Join(tempDir, "nonexistent.txt"),
			want:     false,
			wantErr:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := FileExists(tt.filename)
			if (err != nil) != tt.wantErr {
				t.Errorf("FileExists() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("FileExists() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestWriteAndReadObjectFromYamlFile(t *testing.T) {
	// The backup uses the manifest's basename under /tmp. Reserve a unique
	// name so concurrent runs cannot overwrite one another's backups.
	backup, err := os.CreateTemp("/tmp", "openyurt-pod-*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	backupPath := backup.Name()
	t.Cleanup(func() { os.Remove(backupPath) })
	if err := backup.Close(); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(t.TempDir(), filepath.Base(backupPath))

	pod := &v1.Pod{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "v1",
			Kind:       "Pod",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-pod",
			Namespace: "default",
		},
		Spec: v1.PodSpec{
			Containers: []v1.Container{
				{
					Name:  "nginx",
					Image: "nginx:latest",
				},
			},
		},
	}

	checkPod := func(wantImage string) {
		t.Helper()
		obj, err := ReadObjectFromYamlFile(filePath)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := obj.(*v1.Pod)
		if !ok {
			t.Fatalf("expected a Pod, got %T", obj)
		}
		if got.Name != pod.Name || got.Namespace != pod.Namespace {
			t.Errorf("got %s/%s, want %s/%s", got.Namespace, got.Name, pod.Namespace, pod.Name)
		}
		if len(got.Spec.Containers) != 1 || got.Spec.Containers[0].Image != wantImage {
			t.Errorf("expected one container with image %q, got %v", wantImage, got.Spec.Containers)
		}
	}

	if err := WriteObjectToYamlFile(pod, filePath); err != nil {
		t.Fatalf("writing a new manifest: %v", err)
	}
	checkPod("nginx:latest")
	original, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatal(err)
	}

	pod.Spec.Containers[0].Image = "nginx:1.21"
	if err := WriteObjectToYamlFile(pod, filePath); err != nil {
		t.Fatalf("overwriting the manifest: %v", err)
	}
	checkPod("nginx:1.21")
	saved, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(saved, original) {
		t.Errorf("backup differs from the original manifest: got %q, want %q", saved, original)
	}
}

func TestReadObjectFromYamlFile_Errors(t *testing.T) {
	tempDir := t.TempDir()

	t.Run("non-existent file", func(t *testing.T) {
		_, err := ReadObjectFromYamlFile(filepath.Join(tempDir, "missing.yaml"))
		if err == nil {
			t.Errorf("ReadObjectFromYamlFile() expected error for non-existent file")
		}
	})

	t.Run("invalid yaml content", func(t *testing.T) {
		invalidFile := filepath.Join(tempDir, "invalid.yaml")
		if err := os.WriteFile(invalidFile, []byte("invalid yaml content :::"), 0600); err != nil {
			t.Fatalf("failed to write invalid yaml file: %v", err)
		}
		_, err := ReadObjectFromYamlFile(invalidFile)
		if err == nil {
			t.Errorf("ReadObjectFromYamlFile() expected error for invalid YAML content")
		}
	})
}

func TestWriteObjectToYamlFile_Errors(t *testing.T) {
	pod := &v1.Pod{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "v1",
			Kind:       "Pod",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-pod",
		},
	}

	t.Run("invalid destination directory", func(t *testing.T) {
		invalidPath := filepath.Join(t.TempDir(), "missing", "file.yaml")
		err := WriteObjectToYamlFile(pod, invalidPath)
		if err == nil {
			t.Errorf("WriteObjectToYamlFile() expected error when writing to invalid directory")
		}
	})
}
