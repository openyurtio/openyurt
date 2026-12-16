/*
Copyright 2021 The OpenYurt Authors.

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

package util

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	pb "gopkg.in/cheggaaa/pb.v1"
	"k8s.io/klog/v2"
)

// DownloadFile try to download file from URL and save to savePath multiple times.
func DownloadFile(URL, savePath string, retry int) error {
	var count int
	var err error
	for count = 1; count <= retry; count++ {
		if _, err := os.Stat(savePath); os.IsExist(err) {
			if err := os.Remove(savePath); err != nil {
				return err
			}
		}

		if err = downloadFileOnce(URL, savePath); err != nil {
			continue
		} else {
			break
		}
	}
	if count > retry {
		return err
	}
	return nil
}

// downloadFileOnce download file from URL and save to savePath.
func downloadFileOnce(URL, savePath string) error {
	client := http.Client{Timeout: time.Minute * 10}
	resp, err := client.Get(URL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("server returned non-200 status: %v", resp.Status)
	}
	len, _ := strconv.Atoi(resp.Header.Get("Content-Length"))

	out, err := os.Create(savePath)
	if err != nil {
		return err
	}
	defer out.Close()

	bar := pb.New(int(len)).SetUnits(pb.U_BYTES).SetRefreshRate(time.Second * 1)
	bar.ShowSpeed = true
	bar.Start()

	reader := bar.NewProxyReader(resp.Body)
	if _, err = io.Copy(out, reader); err != nil {
		return err
	}

	bar.Finish()
	return nil
}

// Untar unzip the file to the target directory.
func Untar(tarFile, dest string) error {
	srcFile, err := os.Open(tarFile)
	if err != nil {
		return err
	}
	defer srcFile.Close()

	gr, err := gzip.NewReader(srcFile)
	if err != nil {
		return err
	}
	defer gr.Close()

	// Clean the destination path for reliable comparison.
	cleanDest := filepath.Clean(dest)
	tr := tar.NewReader(gr)
	for {
		hdr, err := tr.Next()
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		destFile := filepath.Join(cleanDest, hdr.Name)

		// This ensures the file path does not escape the destination directory.
		// The separator matters: without it a sibling whose name merely extends
		// cleanDest, such as "<dest>-x/evil", passes the prefix test.
		if destFile != cleanDest && !strings.HasPrefix(destFile, cleanDest+string(os.PathSeparator)) {
			return fmt.Errorf("illegal file path in tar archive: %s", hdr.Name)
		}
		if hdr.Typeflag == tar.TypeDir {
			if _, err := os.Stat(destFile); err != nil {
				if os.IsNotExist(err) {
					if err := os.MkdirAll(destFile, 0775); err != nil {
						return err
					}
					continue
				}
				return err
			}
		} else if hdr.Typeflag == tar.TypeReg {
			// before OpenFile creating the file, use MkdirAll to ensure that the parent directory exists.
			if err := os.MkdirAll(filepath.Dir(destFile), 0755); err != nil {
				return err
			}
			file, err := os.OpenFile(destFile, os.O_CREATE|os.O_RDWR, os.FileMode(hdr.Mode))
			if err != nil {
				klog.Errorf("open file %s error: %v", destFile, err)
				return err
			}
			defer file.Close()
			if _, err := io.Copy(file, tr); err != nil {
				return err
			}
		}
	}
}
