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

package cachemanager

import (
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"k8s.io/client-go/util/workqueue"
)

func errorKeysGauge(t *testing.T) float64 {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range families {
		if strings.HasSuffix(f.GetName(), "_error_keys_count") {
			return f.Metric[0].GetGauge().GetValue()
		}
	}
	t.Fatal("missing error keys gauge")
	return 0
}

func TestErrorKeysCountOnRepeatedPut(t *testing.T) {
	before := errorKeysGauge(t)
	ek := &errorKeys{keys: map[string]string{}, queue: workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[operation]())}
	defer ek.queue.ShutDown()
	ek.put("same", "first error")
	ek.put("same", "updated error")
	if got := errorKeysGauge(t) - before; got != 1 {
		t.Errorf("gauge increased by %v, want 1", got)
	}
	ek.del("same")
	if got := errorKeysGauge(t); got != before {
		t.Errorf("gauge = %v, want %v after removal", got, before)
	}
}
