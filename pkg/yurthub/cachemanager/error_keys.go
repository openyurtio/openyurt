/*
Copyright 2024 The OpenYurt Authors.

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

package cachemanager

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/util/workqueue"
	"k8s.io/klog/v2"

	"github.com/openyurtio/openyurt/pkg/yurthub/metrics"
)

const (
	CompressThresh = 20
)

type errorKeys struct {
	sync.RWMutex
	keys    map[string]string
	queue   workqueue.TypedRateLimitingInterface[operation]
	fileMu  sync.Mutex
	file    *os.File
	count   int
	aofPath string
}

func NewErrorKeys(aofPath string) *errorKeys {
	ek := &errorKeys{
		keys:    make(map[string]string),
		queue:   workqueue.NewTypedRateLimitingQueueWithConfig(workqueue.DefaultTypedItemBasedRateLimiter[operation](), workqueue.TypedRateLimitingQueueConfig[operation]{Name: "error-keys"}),
		aofPath: aofPath,
	}
	err := os.MkdirAll(aofPath, 0755)
	if err != nil {
		klog.Errorf("failed to create dir: %v", err)
		return ek
	}
	file, err := os.OpenFile(filepath.Join(aofPath, "aof"), os.O_CREATE|os.O_RDWR, 0644)
	if err != nil {
		klog.Errorf("failed to open file, persistency is disabled: %v", err)
		return ek
	}
	ek.file = file
	go ek.sync()
	go ek.compress()
	metrics.Metrics.SetErrorKeysPersistencyStatus(1)
	return ek
}

type operator string

const (
	PUT operator = "put"
	DEL operator = "del"
)

type operation struct {
	Operator operator
	Key      string
	Val      string
}

func (ek *errorKeys) put(key string, val string) {
	ek.Lock()
	defer ek.Unlock()
	if _, exists := ek.keys[key]; !exists {
		metrics.Metrics.IncErrorKeysCount()
	}
	ek.keys[key] = val
	ek.queue.AddRateLimited(operation{Operator: PUT, Key: key, Val: val})
}

func (ek *errorKeys) del(key string) {
	ek.Lock()
	defer ek.Unlock()
	if _, ok := ek.keys[key]; !ok {
		return
	}
	delete(ek.keys, key)
	metrics.Metrics.DecErrorKeysCount()
	ek.queue.AddRateLimited(operation{Operator: DEL, Key: key})
}

func (ek *errorKeys) aggregate() string {
	ek.RLock()
	defer ek.RUnlock()
	var messageList []string
	for _, val := range ek.keys {
		messageList = append(messageList, val)
	}
	msg := strings.Join(messageList, "\n")
	return msg
}

func (ek *errorKeys) length() int {
	ek.RLock()
	defer ek.RUnlock()
	return len(ek.keys)
}

func (ek *errorKeys) sync() {
	for ek.processNextOperator() {
	}
}

func (ek *errorKeys) processNextOperator() bool {
	op, quit := ek.queue.Get()
	if quit {
		return false
	}
	defer ek.queue.Done(op)

	data, err := json.Marshal(op)
	if err != nil {
		klog.Errorf("failed to serialize and persist operation: %v", op)
		return false
	}
	ek.fileMu.Lock()
	defer ek.fileMu.Unlock()
	ek.file.Write(append(data, '\n'))
	ek.file.Sync()
	ek.count++
	return true
}

func (ek *errorKeys) getCount() int {
	ek.fileMu.Lock()
	defer ek.fileMu.Unlock()
	return ek.count
}

func (ek *errorKeys) compress() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		if !ek.queue.ShuttingDown() {
			if ek.getCount() > ek.length()+CompressThresh {
				ek.rewrite()
			}
		} else {
			return
		}
	}
}

func (ek *errorKeys) rewrite() {
	ek.RLock()
	defer ek.RUnlock()
	count := 0
	file, err := os.OpenFile(filepath.Join(ek.aofPath, "tmp_aof"), os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0644)
	if err != nil {
		klog.Errorf("failed to open file: %v", err)
		return
	}
	for key, val := range ek.keys {
		op := operation{
			Key:      key,
			Val:      val,
			Operator: PUT,
		}
		data, err := json.Marshal(op)
		if err != nil {
			return
		}
		file.Write(append(data, '\n'))
		count++
	}
	file.Sync()
	file.Close()

	ctx, cancel := context.WithCancel(context.TODO())
	defer cancel()
	err = wait.PollUntilContextTimeout(ctx, time.Second, time.Minute, true,
		func(ctx context.Context) (bool, error) {
			if ek.queue.Len() == 0 {
				return true, nil
			}
			return false, nil
		})
	if err != nil {
		klog.Errorf("failed to wait for queue to be empty")
		return
	}
	ek.swapAOF(count)
}

func (ek *errorKeys) swapAOF(count int) {
	ek.fileMu.Lock()
	defer ek.fileMu.Unlock()
	ek.file.Close()

	aofPath := filepath.Join(ek.aofPath, "aof")
	err := os.Rename(filepath.Join(ek.aofPath, "tmp_aof"), aofPath)
	if err != nil {
		klog.Errorf("failed to rename tmp_aof to aof, %v", err)
		// Compaction failed: keep serving the unchanged aof and do not update
		// the count, so ek.count stays in sync with the on-disk file.
		if file, oerr := os.OpenFile(aofPath, os.O_RDWR|os.O_APPEND, 0644); oerr != nil {
			klog.ErrorS(oerr, "failed to reopen aof after failed rename", "name", aofPath)
			metrics.Metrics.SetErrorKeysPersistencyStatus(0)
			ek.queue.ShutDown()
		} else {
			ek.file = file
		}
		return
	}
	file, err := os.OpenFile(aofPath, os.O_RDWR|os.O_APPEND, 0644)
	if err != nil {
		klog.ErrorS(err, "failed to open file", "name", aofPath)
		metrics.Metrics.SetErrorKeysPersistencyStatus(0)
		ek.queue.ShutDown()
		return
	}
	ek.file = file
	ek.count = count
}

func (ek *errorKeys) recover() {
	var file *os.File
	var err error
	if ek.file == nil {
		file, err = os.OpenFile(filepath.Join(ek.aofPath, "aof"), os.O_RDWR, 0644)
		if err != nil {
			return
		}
	} else {
		file = ek.file
	}
	scanner := bufio.NewScanner(file)
	var operations []operation
	for scanner.Scan() {
		bytes := scanner.Bytes()
		var operation operation
		if err := json.Unmarshal(bytes, &operation); err != nil {
			klog.Errorf("failed to unmarshal AOF operation, skipping corrupted entry: %v", err)
			continue
		}
		operations = append(operations, operation)
	}
	for _, op := range operations {
		switch op.Operator {
		case PUT:
			ek.keys[op.Key] = op.Val
		case DEL:
			delete(ek.keys, op.Key)
		}
	}
}
