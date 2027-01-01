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

package yurtnodeconversion

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	appsv1beta2 "github.com/openyurtio/openyurt/pkg/apis/apps/v1beta2"
	nodeservant "github.com/openyurtio/openyurt/pkg/node-servant"
	"github.com/openyurtio/openyurt/pkg/projectinfo"
	conversionconfig "github.com/openyurtio/openyurt/pkg/yurtmanager/controller/yurtnodeconversion/config"
)

const testWorkingNamespace = "openyurt-test-system"

func TestReconcileCreateConvertJob(t *testing.T) {
	r, cli := newReconcilerForTest(t, newNode("node-a", map[string]string{
		projectinfo.GetNodePoolLabel(): "pool-a",
	}, false, nil), newEdgeNodePool("pool-a"))

	_, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Name: "node-a"}})
	require.NoError(t, err)

	node := &corev1.Node{}
	require.NoError(t, cli.Get(context.Background(), types.NamespacedName{Name: "node-a"}, node))
	assert.True(t, node.Spec.Unschedulable)

	cond := getConversionCondition(node)
	require.NotNil(t, cond)
	assert.Equal(t, corev1.ConditionFalse, cond.Status)
	assert.Equal(t, reasonConverting, cond.Reason)

	job := &batchv1.Job{}
	require.NoError(t, cli.Get(context.Background(), types.NamespacedName{
		Namespace: r.conversionJobNamespace(),
		Name:      conversionJobName("node-a"),
	}, job))
	assert.Equal(t, "node-a", job.Labels[nodeservant.ConversionNodeLabelKey])
	assert.Contains(t, job.Spec.Template.Spec.Containers[0].Args[0], "convert")
	assert.Contains(t, job.Spec.Template.Spec.Containers[0].Args[0], "--nodepool-name=pool-a")
	assert.Contains(t, job.Finalizers, conversionJobFinalizer)
}

func TestReconcileConvertSuccess(t *testing.T) {
	node := newNode("node-a", map[string]string{
		projectinfo.GetNodePoolLabel(): "pool-a",
	}, true, newNodeCondition(reasonConverting, corev1.ConditionFalse))
	job := newConversionJobForTest(t, actionConvert, "node-a")
	job.Status.Conditions = []batchv1.JobCondition{{
		Type:   batchv1.JobComplete,
		Status: corev1.ConditionTrue,
	}}
	job.Status.Succeeded = 1

	r, cli := newReconcilerForTest(t, node, job)

	_, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Name: "node-a"}})
	require.NoError(t, err)

	updatedNode := &corev1.Node{}
	require.NoError(t, cli.Get(context.Background(), types.NamespacedName{Name: "node-a"}, updatedNode))
	assert.False(t, updatedNode.Spec.Unschedulable)
	assert.Equal(t, "true", updatedNode.Labels[projectinfo.GetEdgeWorkerLabelKey()])
	assert.Equal(t, "pool-a", updatedNode.Labels["topology.kubernetes.io/zone"])

	cond := getConversionCondition(updatedNode)
	require.NotNil(t, cond)
	assert.Equal(t, corev1.ConditionFalse, cond.Status)
	assert.Equal(t, reasonConverted, cond.Reason)
}

func TestReconcileConvertFailure(t *testing.T) {
	node := newNode("node-a", map[string]string{
		projectinfo.GetNodePoolLabel(): "pool-a",
	}, true, newNodeCondition(reasonConverting, corev1.ConditionFalse))
	job := newConversionJobForTest(t, actionConvert, "node-a")
	job.Status.Conditions = []batchv1.JobCondition{{
		Type:    batchv1.JobFailed,
		Status:  corev1.ConditionTrue,
		Message: "convert failed",
	}}

	r, cli := newReconcilerForTest(t, node, job)

	_, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Name: "node-a"}})
	require.NoError(t, err)

	updatedNode := &corev1.Node{}
	require.NoError(t, cli.Get(context.Background(), types.NamespacedName{Name: "node-a"}, updatedNode))
	assert.True(t, updatedNode.Spec.Unschedulable)
	assert.Empty(t, updatedNode.Labels[projectinfo.GetEdgeWorkerLabelKey()])

	cond := getConversionCondition(updatedNode)
	require.NotNil(t, cond)
	assert.Equal(t, corev1.ConditionTrue, cond.Status)
	assert.Equal(t, reasonConvertFailed, cond.Reason)
	assert.Equal(t, "convert failed", cond.Message)
}

func TestReconcileRecreateConvertJobAfterFailedConditionWhenJobMissing(t *testing.T) {
	node := newNode("node-a", map[string]string{
		projectinfo.GetNodePoolLabel(): "pool-a",
	}, false, newNodeCondition(reasonConvertFailed, corev1.ConditionTrue))

	r, cli := newReconcilerForTest(t, node, newEdgeNodePool("pool-a"))

	_, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Name: "node-a"}})
	require.NoError(t, err)

	updatedNode := &corev1.Node{}
	require.NoError(t, cli.Get(context.Background(), types.NamespacedName{Name: "node-a"}, updatedNode))
	assert.True(t, updatedNode.Spec.Unschedulable)

	cond := getConversionCondition(updatedNode)
	require.NotNil(t, cond)
	assert.Equal(t, corev1.ConditionFalse, cond.Status)
	assert.Equal(t, reasonConverting, cond.Reason)

	job := &batchv1.Job{}
	require.NoError(t, cli.Get(context.Background(), types.NamespacedName{
		Namespace: r.conversionJobNamespace(),
		Name:      conversionJobName("node-a"),
	}, job))
	assert.Contains(t, job.Spec.Template.Spec.Containers[0].Args[0], "convert")
}

func TestReconcileCreateRevertJob(t *testing.T) {
	r, cli := newReconcilerForTest(t, newNode("node-a", map[string]string{
		projectinfo.GetEdgeWorkerLabelKey(): "true",
	}, false, nil))

	_, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Name: "node-a"}})
	require.NoError(t, err)

	node := &corev1.Node{}
	require.NoError(t, cli.Get(context.Background(), types.NamespacedName{Name: "node-a"}, node))
	assert.True(t, node.Spec.Unschedulable)

	cond := getConversionCondition(node)
	require.NotNil(t, cond)
	assert.Equal(t, corev1.ConditionFalse, cond.Status)
	assert.Equal(t, reasonReverting, cond.Reason)

	job := &batchv1.Job{}
	require.NoError(t, cli.Get(context.Background(), types.NamespacedName{
		Namespace: r.conversionJobNamespace(),
		Name:      conversionJobName("node-a"),
	}, job))
	assert.Equal(t, "/usr/local/bin/entry.sh revert --node-name=node-a", job.Spec.Template.Spec.Containers[0].Args[0])
	assert.Contains(t, job.Finalizers, conversionJobFinalizer)
}

func TestReconcileRevertSuccess(t *testing.T) {
	node := newNode("node-a", map[string]string{
		projectinfo.GetEdgeWorkerLabelKey(): "true",
	}, true, newNodeCondition(reasonReverting, corev1.ConditionFalse))
	job := newConversionJobForTest(t, actionRevert, "node-a")
	job.Status.Conditions = []batchv1.JobCondition{{
		Type:   batchv1.JobComplete,
		Status: corev1.ConditionTrue,
	}}
	job.Status.Succeeded = 1

	r, cli := newReconcilerForTest(t, node, job)

	_, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Name: "node-a"}})
	require.NoError(t, err)

	updatedNode := &corev1.Node{}
	require.NoError(t, cli.Get(context.Background(), types.NamespacedName{Name: "node-a"}, updatedNode))
	assert.False(t, updatedNode.Spec.Unschedulable)
	assert.NotContains(t, updatedNode.Labels, projectinfo.GetEdgeWorkerLabelKey())
	assert.NotContains(t, updatedNode.Labels, "topology.kubernetes.io/zone")

	cond := getConversionCondition(updatedNode)
	require.NotNil(t, cond)
	assert.Equal(t, corev1.ConditionFalse, cond.Status)
	assert.Equal(t, reasonReverted, cond.Reason)
}

func TestReconcileRevertFailure(t *testing.T) {
	node := newNode("node-a", map[string]string{
		projectinfo.GetEdgeWorkerLabelKey(): "true",
	}, true, newNodeCondition(reasonReverting, corev1.ConditionFalse))
	job := newConversionJobForTest(t, actionRevert, "node-a")
	job.Status.Conditions = []batchv1.JobCondition{{
		Type:    batchv1.JobFailed,
		Status:  corev1.ConditionTrue,
		Message: "revert failed",
	}}

	r, cli := newReconcilerForTest(t, node, job)

	_, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Name: "node-a"}})
	require.NoError(t, err)

	updatedNode := &corev1.Node{}
	require.NoError(t, cli.Get(context.Background(), types.NamespacedName{Name: "node-a"}, updatedNode))
	assert.True(t, updatedNode.Spec.Unschedulable)
	assert.Equal(t, "true", updatedNode.Labels[projectinfo.GetEdgeWorkerLabelKey()])

	cond := getConversionCondition(updatedNode)
	require.NotNil(t, cond)
	assert.Equal(t, corev1.ConditionTrue, cond.Status)
	assert.Equal(t, reasonRevertFailed, cond.Reason)
	assert.Equal(t, "revert failed", cond.Message)
}

func TestReconcileResumeInterruptedFinalizationWithoutJob(t *testing.T) {
	node := newNode("node-a", map[string]string{
		projectinfo.GetNodePoolLabel():      "pool-a",
		projectinfo.GetEdgeWorkerLabelKey(): "true",
	}, true, newNodeCondition(reasonConverting, corev1.ConditionFalse))

	r, cli := newReconcilerForTest(t, node)

	_, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Name: "node-a"}})
	require.NoError(t, err)

	updatedNode := &corev1.Node{}
	require.NoError(t, cli.Get(context.Background(), types.NamespacedName{Name: "node-a"}, updatedNode))
	assert.False(t, updatedNode.Spec.Unschedulable)
	assert.Equal(t, "true", updatedNode.Labels[projectinfo.GetEdgeWorkerLabelKey()])

	cond := getConversionCondition(updatedNode)
	require.NotNil(t, cond)
	assert.Equal(t, corev1.ConditionFalse, cond.Status)
	assert.Equal(t, reasonConverted, cond.Reason)
}

func TestReconcileDeleteStaleFinishedJob(t *testing.T) {
	node := newNode("node-a", map[string]string{
		projectinfo.GetEdgeWorkerLabelKey(): "true",
	}, false, nil)
	job := newConversionJobForTest(t, actionConvert, "node-a")
	job.Status.Conditions = []batchv1.JobCondition{{
		Type:   batchv1.JobComplete,
		Status: corev1.ConditionTrue,
	}}
	job.Status.Succeeded = 1

	r, cli := newReconcilerForTest(t, node, job)

	result, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Name: "node-a"}})
	require.NoError(t, err)
	assert.True(t, result.Requeue)

	deletedJob := &batchv1.Job{}
	err = cli.Get(context.Background(), types.NamespacedName{
		Namespace: r.conversionJobNamespace(),
		Name:      conversionJobName("node-a"),
	}, deletedJob)
	assert.Error(t, err)
}

// TestReconcileTransitionToOppositeRound changes the NodePool label while a Job is still
// running and follows the node until the opposite round is done. The node must stay
// cordoned from the first round until the end of the second one.
func TestReconcileTransitionToOppositeRound(t *testing.T) {
	poolLabel, edgeLabel := projectinfo.GetNodePoolLabel(), projectinfo.GetEdgeWorkerLabelKey()

	// labels are the node's labels after the user changed the NodePool label mid-round
	convertRemoved := map[string]string{}
	revertReAdded := map[string]string{poolLabel: "pool-b", edgeLabel: "true", zoneLabel: "pool-a"}

	tests := map[string]struct {
		labels          map[string]string
		firstAction     string
		firstJobResult  batchv1.JobConditionType
		edgeBetween     string
		secondAction    string
		finalEdgeWorker string
		finalZone       string
		finalReason     string
	}{
		"convert succeeds then reverts": {convertRemoved, actionConvert, batchv1.JobComplete, "true", actionRevert, "", "", reasonReverted},
		"convert fails then reverts":    {convertRemoved, actionConvert, batchv1.JobFailed, "true", actionRevert, "", "", reasonReverted},
		"revert succeeds then converts": {revertReAdded, actionRevert, batchv1.JobComplete, "", actionConvert, "true", "pool-b", reasonConverted},
		"revert fails then converts":    {revertReAdded, actionRevert, batchv1.JobFailed, "", actionConvert, "true", "pool-b", reasonConverted},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			node := newNode("node-a", tt.labels, true, newNodeCondition(conditionReasonForInProgress(tt.firstAction), corev1.ConditionFalse))
			r, cli := newReconcilerForTest(t, node, newConversionJobForTest(t, tt.firstAction, "node-a"),
				newEdgeNodePool("pool-a"), newEdgeNodePool("pool-b"))

			// The stale Job is still running: keep it and wait
			assert.False(t, reconcileNodeForTest(t, r).Requeue)
			assertConversionJobAction(t, r, tt.firstAction)
			current := getNodeForTest(t, cli)
			assert.True(t, current.Spec.Unschedulable)
			assert.Equal(t, tt.labels[edgeLabel], current.Labels[edgeLabel])

			// The stale Job finishes: delete it and record the pending round
			finishConversionJobForTest(t, r, tt.firstJobResult)
			assert.True(t, reconcileNodeForTest(t, r).Requeue)
			assertConversionJobAction(t, r, actionNone)
			current = getNodeForTest(t, cli)
			assert.True(t, current.Spec.Unschedulable)
			assert.Equal(t, tt.edgeBetween, current.Labels[edgeLabel])
			assert.Equal(t, tt.firstJobResult == batchv1.JobFailed, getConversionCondition(current).Status == corev1.ConditionTrue)

			// The opposite round starts
			reconcileNodeForTest(t, r)
			assertConversionJobAction(t, r, tt.secondAction)
			current = getNodeForTest(t, cli)
			assert.True(t, current.Spec.Unschedulable)
			assert.Equal(t, conditionReasonForInProgress(tt.secondAction), getConversionCondition(current).Reason)

			// The opposite round succeeds: only now is the node schedulable again
			finishConversionJobForTest(t, r, batchv1.JobComplete)
			reconcileNodeForTest(t, r)
			current = getNodeForTest(t, cli)
			assert.False(t, current.Spec.Unschedulable)
			assert.Equal(t, tt.finalEdgeWorker, current.Labels[edgeLabel])
			assert.Equal(t, tt.finalZone, current.Labels[zoneLabel])
			assert.Equal(t, tt.finalReason, getConversionCondition(current).Reason)
		})
	}
}

// The user can change the label back after the stale Job is gone but before the opposite
// round starts. The node must end up settled and not stay cordoned.
func TestReconcileLabelRestoredBetweenRounds(t *testing.T) {
	for _, result := range []batchv1.JobConditionType{batchv1.JobComplete, batchv1.JobFailed} {
		t.Run(string(result), func(t *testing.T) {
			node := newNode("node-a", nil, true, newNodeCondition(reasonConverting, corev1.ConditionFalse))
			r, cli := newReconcilerForTest(t, node, newConversionJobForTest(t, actionConvert, "node-a"), newEdgeNodePool("pool-a"))
			finishConversionJobForTest(t, r, result)
			require.True(t, reconcileNodeForTest(t, r).Requeue)

			current := getNodeForTest(t, cli)
			current.Labels[projectinfo.GetNodePoolLabel()] = "pool-a"
			require.NoError(t, cli.Update(context.Background(), current))
			reconcileNodeForTest(t, r)

			if result == batchv1.JobFailed {
				// the failed convert has to run again
				assertConversionJobAction(t, r, actionConvert)
				assert.True(t, getNodeForTest(t, cli).Spec.Unschedulable)
				finishConversionJobForTest(t, r, batchv1.JobComplete)
				reconcileNodeForTest(t, r)
			}

			current = getNodeForTest(t, cli)
			assert.False(t, current.Spec.Unschedulable)
			assert.Equal(t, "true", current.Labels[projectinfo.GetEdgeWorkerLabelKey()])
			assert.Equal(t, reasonConverted, getConversionCondition(current).Reason)
		})
	}
}

func TestReconcileRevertSuccessWithCloudNodePool(t *testing.T) {
	node := newNode("node-a", map[string]string{
		projectinfo.GetNodePoolLabel():      "pool-cloud",
		projectinfo.GetEdgeWorkerLabelKey(): "true",
	}, true, newNodeCondition(reasonReverting, corev1.ConditionFalse))
	r, cli := newReconcilerForTest(t, node, newConversionJobForTest(t, actionRevert, "node-a"), newCloudNodePool("pool-cloud"))
	finishConversionJobForTest(t, r, batchv1.JobComplete)

	reconcileNodeForTest(t, r)

	current := getNodeForTest(t, cli)
	assert.False(t, current.Spec.Unschedulable)
	assert.Empty(t, current.Labels[projectinfo.GetEdgeWorkerLabelKey()])
	assert.Equal(t, reasonReverted, getConversionCondition(current).Reason)
}

func TestReconcileResumeUnsettledRoundWithoutJob(t *testing.T) {
	noLabels := map[string]string{}
	edgePool := map[string]string{projectinfo.GetNodePoolLabel(): "pool-a", projectinfo.GetEdgeWorkerLabelKey(): "true"}
	cloudPool := map[string]string{projectinfo.GetNodePoolLabel(): "pool-cloud", projectinfo.GetEdgeWorkerLabelKey(): "true"}

	tests := map[string]struct {
		labels map[string]string
		reason string
		status corev1.ConditionStatus
		action string
	}{
		"label removed during convert":       {noLabels, reasonConverting, corev1.ConditionFalse, actionRevert},
		"label removed after failed convert": {noLabels, reasonConvertFailed, corev1.ConditionTrue, actionRevert},
		"label added during revert":          {edgePool, reasonReverting, corev1.ConditionFalse, actionConvert},
		"label added after failed revert":    {edgePool, reasonRevertFailed, corev1.ConditionTrue, actionConvert},
		"cloud pool after failed revert":     {cloudPool, reasonRevertFailed, corev1.ConditionTrue, actionRevert},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			node := newNode("node-a", tt.labels, true, newNodeCondition(tt.reason, tt.status))
			assert.True(t, nodePoolLabelPredicate().Create(event.CreateEvent{Object: node}))
			r, cli := newReconcilerForTest(t, node, newEdgeNodePool("pool-a"), newCloudNodePool("pool-cloud"))

			reconcileNodeForTest(t, r)

			assertConversionJobAction(t, r, tt.action)
			current := getNodeForTest(t, cli)
			assert.True(t, current.Spec.Unschedulable)
			assert.Equal(t, tt.action == actionRevert, isEdgeWorkerNode(current))
			assert.Equal(t, conditionReasonForInProgress(tt.action), getConversionCondition(current).Reason)
		})
	}
}

func reconcileNodeForTest(t *testing.T, r *ReconcileYurtNodeConversion) reconcile.Result {
	t.Helper()
	result, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Name: "node-a"}})
	require.NoError(t, err)
	return result
}

func getNodeForTest(t *testing.T, cli client.Client) *corev1.Node {
	t.Helper()
	node := &corev1.Node{}
	require.NoError(t, cli.Get(context.Background(), types.NamespacedName{Name: "node-a"}, node))
	return node
}

// assertConversionJobAction checks the direction of the existing Job, actionNone means no Job
func assertConversionJobAction(t *testing.T, r *ReconcileYurtNodeConversion, expected string) {
	t.Helper()
	job, err := r.getConversionJob(context.Background(), "node-a")
	require.NoError(t, err)
	action, err := jobAction(job)
	require.NoError(t, err)
	assert.Equal(t, expected, action)
}

func finishConversionJobForTest(t *testing.T, r *ReconcileYurtNodeConversion, result batchv1.JobConditionType) {
	t.Helper()
	job, err := r.getConversionJob(context.Background(), "node-a")
	require.NoError(t, err)
	require.NotNil(t, job)
	job.Status.Conditions = []batchv1.JobCondition{{Type: result, Status: corev1.ConditionTrue}}
	require.NoError(t, r.Status().Update(context.Background(), job))
}

func TestReconcileIgnoreDeletingStaleJob(t *testing.T) {
	node := newNode("node-a", map[string]string{
		projectinfo.GetEdgeWorkerLabelKey(): "true",
	}, false, nil)
	job := newConversionJobForTest(t, actionConvert, "node-a")
	job.Status.Conditions = []batchv1.JobCondition{{
		Type:   batchv1.JobComplete,
		Status: corev1.ConditionTrue,
	}}
	job.Status.Succeeded = 1
	now := metav1.Now()
	job.DeletionTimestamp = &now
	job.Finalizers = []string{"dummy-finalizer"}

	r, cli := newReconcilerForTest(t, node, job)

	result, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Name: "node-a"}})
	require.NoError(t, err)
	assert.False(t, result.Requeue)

	ignoredJob := &batchv1.Job{}
	err = cli.Get(context.Background(), types.NamespacedName{
		Namespace: r.conversionJobNamespace(),
		Name:      conversionJobName("node-a"),
	}, ignoredJob)
	assert.NoError(t, err)
}

func TestReconcileKeepRunningJobInProgress(t *testing.T) {
	node := newNode("node-a", map[string]string{
		projectinfo.GetNodePoolLabel(): "pool-a",
	}, false, nil)
	job := newConversionJobForTest(t, actionConvert, "node-a")

	r, cli := newReconcilerForTest(t, node, job)

	_, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Name: "node-a"}})
	require.NoError(t, err)

	updatedNode := &corev1.Node{}
	require.NoError(t, cli.Get(context.Background(), types.NamespacedName{Name: "node-a"}, updatedNode))
	assert.True(t, updatedNode.Spec.Unschedulable)

	cond := getConversionCondition(updatedNode)
	require.NotNil(t, cond)
	assert.Equal(t, corev1.ConditionFalse, cond.Status)
	assert.Equal(t, reasonConverting, cond.Reason)
}

func TestReconcileIgnoreDeletingNode(t *testing.T) {
	now := metav1.Now()
	node := newNode("node-a", map[string]string{
		projectinfo.GetNodePoolLabel(): "pool-a",
	}, false, nil)
	node.DeletionTimestamp = &now
	node.Finalizers = []string{"openyurt.io/test-finalizer"}

	r, cli := newReconcilerForTest(t, node)

	_, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Name: "node-a"}})
	require.NoError(t, err)

	job := &batchv1.Job{}
	err = cli.Get(context.Background(), types.NamespacedName{
		Namespace: r.conversionJobNamespace(),
		Name:      conversionJobName("node-a"),
	}, job)
	assert.Error(t, err)
}

func TestJobAction(t *testing.T) {
	convertJob := newConversionJobForTest(t, actionConvert, "node-a")
	action, err := jobAction(convertJob)
	require.NoError(t, err)
	assert.Equal(t, actionConvert, action)

	revertJob := newConversionJobForTest(t, actionRevert, "node-a")
	action, err = jobAction(revertJob)
	require.NoError(t, err)
	assert.Equal(t, actionRevert, action)

	malformedJob := newConversionJobForTest(t, actionRevert, "node-a")
	malformedJob.Spec.Template.Spec.Containers[0].Args = []string{"/usr/local/bin/entry.sh unknown"}
	action, err = jobAction(malformedJob)
	require.Error(t, err)
	assert.Equal(t, actionNone, action)
}

func TestValidateConversionJobRequest(t *testing.T) {
	require.NoError(t, validateConversionJobRequest("node-a", "pool-a", actionConvert, "openyurt/node-servant:latest"))
	require.NoError(t, validateConversionJobRequest("node-a", "", actionRevert, "openyurt/node-servant:latest"))

	err := validateConversionJobRequest("node-a", "", actionConvert, "openyurt/node-servant:latest")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nodepool name is empty")

	err = validateConversionJobRequest("node-a", "pool-a", actionConvert, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "node-servant image is empty")
}

func TestInterruptedFinalizationAction(t *testing.T) {
	node := newNode("node-a", map[string]string{
		projectinfo.GetNodePoolLabel():      "pool-a",
		projectinfo.GetEdgeWorkerLabelKey(): "true",
	}, true, newNodeCondition(reasonConverting, corev1.ConditionFalse))
	assert.Equal(t, actionConvert, interruptedFinalizationAction(node, getConversionCondition(node)))

	node = newNode("node-a", map[string]string{
		projectinfo.GetNodePoolLabel():      "pool-a",
		projectinfo.GetEdgeWorkerLabelKey(): "true",
	}, true, nil)
	assert.Equal(t, actionNone, interruptedFinalizationAction(node, getConversionCondition(node)))

	node = newNode("node-a", nil, true, newNodeCondition(reasonReverting, corev1.ConditionFalse))
	assert.Equal(t, actionRevert, interruptedFinalizationAction(node, getConversionCondition(node)))
}

func TestNodePoolLabelPredicate(t *testing.T) {
	predicate := nodePoolLabelPredicate()

	assert.True(t, predicate.Create(event.CreateEvent{
		Object: newNode("node-a", map[string]string{
			projectinfo.GetNodePoolLabel(): "pool-a",
		}, false, nil),
	}))
	assert.False(t, predicate.Create(event.CreateEvent{
		Object: newNode("node-a", nil, false, nil),
	}))
	assert.True(t, predicate.Create(event.CreateEvent{
		Object: newNode("node-a", map[string]string{
			projectinfo.GetEdgeWorkerLabelKey(): "true",
		}, false, nil),
	}))

	assert.True(t, predicate.Update(event.UpdateEvent{
		ObjectOld: newNode("node-a", nil, false, nil),
		ObjectNew: newNode("node-a", map[string]string{
			projectinfo.GetNodePoolLabel(): "pool-a",
		}, false, nil),
	}))
	assert.True(t, predicate.Update(event.UpdateEvent{
		ObjectOld: newNode("node-a", map[string]string{
			projectinfo.GetNodePoolLabel(): "pool-a",
		}, false, nil),
		ObjectNew: newNode("node-a", nil, false, nil),
	}))
	assert.False(t, predicate.Update(event.UpdateEvent{
		ObjectOld: newNode("node-a", map[string]string{
			projectinfo.GetNodePoolLabel(): "pool-a",
		}, false, nil),
		ObjectNew: newNode("node-a", map[string]string{
			projectinfo.GetNodePoolLabel(): "pool-b",
		}, false, nil),
	}))
	assert.True(t, predicate.Update(event.UpdateEvent{
		ObjectOld: newNode("node-a", nil, false, nil),
		ObjectNew: newNode("node-a", map[string]string{
			projectinfo.GetEdgeWorkerLabelKey(): "true",
		}, false, nil),
	}))
	assert.True(t, predicate.Update(event.UpdateEvent{
		ObjectOld: newNode("node-a", map[string]string{
			projectinfo.GetEdgeWorkerLabelKey(): "true",
		}, false, nil),
		ObjectNew: newNode("node-a", nil, false, nil),
	}))
	assert.False(t, predicate.Update(event.UpdateEvent{
		ObjectOld: newNode("node-a", map[string]string{
			projectinfo.GetEdgeWorkerLabelKey(): "true",
		}, false, nil),
		ObjectNew: newNode("node-a", map[string]string{
			projectinfo.GetEdgeWorkerLabelKey(): "true",
			"example.com/marker":                "stable",
		}, false, nil),
	}))
}

func TestConversionJobPredicate(t *testing.T) {
	predicate := conversionJobPredicate()

	conversionJob := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{
		Name: "job-a",
		Labels: map[string]string{
			nodeservant.ConversionNodeLabelKey: "node-a",
		},
	}}
	plainJob := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: "job-b"}}

	assert.True(t, predicate.Create(event.CreateEvent{Object: conversionJob}))
	assert.False(t, predicate.Create(event.CreateEvent{Object: plainJob}))

	assert.True(t, predicate.Update(event.UpdateEvent{
		ObjectOld: conversionJob,
		ObjectNew: plainJob,
	}))
	assert.True(t, predicate.Update(event.UpdateEvent{
		ObjectOld: plainJob,
		ObjectNew: conversionJob,
	}))
	assert.False(t, predicate.Update(event.UpdateEvent{
		ObjectOld: plainJob,
		ObjectNew: plainJob,
	}))

	assert.True(t, predicate.Delete(event.DeleteEvent{Object: conversionJob}))
	assert.False(t, predicate.Delete(event.DeleteEvent{Object: plainJob}))
	assert.True(t, predicate.Generic(event.GenericEvent{Object: conversionJob}))
	assert.False(t, predicate.Generic(event.GenericEvent{Object: plainJob}))
}

func TestReconcileSkipCloudNodePool(t *testing.T) {
	r, cli := newReconcilerForTest(t, newNode("node-a", map[string]string{
		projectinfo.GetNodePoolLabel(): "cloud-pool",
	}, false, nil), newCloudNodePool("cloud-pool"))

	_, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Name: "node-a"}})
	require.NoError(t, err)

	// Node should NOT be cordoned and no Job should be created
	node := &corev1.Node{}
	require.NoError(t, cli.Get(context.Background(), types.NamespacedName{Name: "node-a"}, node))
	assert.False(t, node.Spec.Unschedulable)

	job := &batchv1.Job{}
	err = cli.Get(context.Background(), types.NamespacedName{
		Namespace: r.conversionJobNamespace(),
		Name:      conversionJobName("node-a"),
	}, job)
	assert.Error(t, err, "expected no conversion job for Cloud NodePool")
}

func TestEnsureConvertZoneLabel(t *testing.T) {
	t.Run("adds zone label when absent", func(t *testing.T) {
		r, cli := newReconcilerForTest(t, newNode("node-a", map[string]string{
			projectinfo.GetNodePoolLabel(): "pool-a",
		}, false, nil))

		require.NoError(t, r.ensureTopologyZoneLabel(context.Background(), "node-a", true, "pool-a"))

		node := &corev1.Node{}
		require.NoError(t, cli.Get(context.Background(), types.NamespacedName{Name: "node-a"}, node))
		assert.Equal(t, "pool-a", node.Labels[zoneLabel])
	})

	t.Run("keeps existing zone label", func(t *testing.T) {
		r, cli := newReconcilerForTest(t, newNode("node-b", map[string]string{
			zoneLabel: "custom-zone",
		}, false, nil))

		require.NoError(t, r.ensureTopologyZoneLabel(context.Background(), "node-b", true, "pool-a"))

		node := &corev1.Node{}
		require.NoError(t, cli.Get(context.Background(), types.NamespacedName{Name: "node-b"}, node))
		assert.Equal(t, "custom-zone", node.Labels[zoneLabel])
	})

	t.Run("skips when nodepool name is empty", func(t *testing.T) {
		r, cli := newReconcilerForTest(t, newNode("node-c", map[string]string{}, false, nil))

		require.NoError(t, r.ensureTopologyZoneLabel(context.Background(), "node-c", true, ""))

		node := &corev1.Node{}
		require.NoError(t, cli.Get(context.Background(), types.NamespacedName{Name: "node-c"}, node))
		_, ok := node.Labels[zoneLabel]
		assert.False(t, ok)
	})
}

func newReconcilerForTest(t *testing.T, objs ...client.Object) (*ReconcileYurtNodeConversion, client.Client) {
	t.Helper()

	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, appsv1beta2.AddToScheme(scheme))

	builder := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...)
	builder = builder.WithStatusSubresource(&corev1.Node{})
	cli := builder.Build()

	return &ReconcileYurtNodeConversion{
		Client:           cli,
		nodeServantImage: "openyurt/node-servant:latest",
		jobNamespace:     testWorkingNamespace,
		cfg: conversionconfig.YurtNodeConversionControllerConfiguration{
			ConcurrentYurtNodeConversionWorkers: 1,
		},
	}, cli
}

func newNode(name string, labels map[string]string, unschedulable bool, cond *corev1.NodeCondition) *corev1.Node {
	nodeLabels := map[string]string{}
	for k, v := range labels {
		nodeLabels[k] = v
	}

	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name:   name,
			Labels: nodeLabels,
		},
		Spec: corev1.NodeSpec{
			Unschedulable: unschedulable,
		},
	}
	if cond != nil {
		node.Status.Conditions = append(node.Status.Conditions, *cond)
	}
	return node
}

func newNodeCondition(reason string, status corev1.ConditionStatus) *corev1.NodeCondition {
	now := metav1.Now()
	return &corev1.NodeCondition{
		Type:               conversionConditionType,
		Status:             status,
		Reason:             reason,
		Message:            strings.ToLower(reason),
		LastHeartbeatTime:  now,
		LastTransitionTime: now,
	}
}

func newConversionJobForTest(t *testing.T, action, nodeName string) *batchv1.Job {
	t.Helper()

	renderCtx := map[string]string{
		"jobNamespace":     testWorkingNamespace,
		"nodeServantImage": "openyurt/node-servant:latest",
	}
	if action == actionConvert {
		renderCtx["nodePoolName"] = "pool-a"
	}

	job, err := nodeservant.RenderNodeServantJob(action, renderCtx, nodeName)
	require.NoError(t, err)
	job.Finalizers = append(job.Finalizers, conversionJobFinalizer)
	return job
}

func newEdgeNodePool(name string) *appsv1beta2.NodePool {
	return &appsv1beta2.NodePool{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:       appsv1beta2.NodePoolSpec{Type: appsv1beta2.Edge},
	}
}

func newCloudNodePool(name string) *appsv1beta2.NodePool {
	return &appsv1beta2.NodePool{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:       appsv1beta2.NodePoolSpec{Type: appsv1beta2.Cloud},
	}
}

func TestConvertSuccessKeepsExistingNonNodePoolZoneLabel(t *testing.T) {
	node := newNode("node-a", map[string]string{
		projectinfo.GetNodePoolLabel(): "pool-a",
		"topology.kubernetes.io/zone":  "old-zone",
	}, true, newNodeCondition(reasonConverting, corev1.ConditionFalse))
	job := newConversionJobForTest(t, actionConvert, "node-a")
	job.Status.Conditions = []batchv1.JobCondition{{
		Type:   batchv1.JobComplete,
		Status: corev1.ConditionTrue,
	}}
	job.Status.Succeeded = 1

	r, cli := newReconcilerForTest(t, node, job)

	_, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Name: "node-a"}})
	require.NoError(t, err)

	updatedNode := &corev1.Node{}
	require.NoError(t, cli.Get(context.Background(), types.NamespacedName{Name: "node-a"}, updatedNode))
	assert.Equal(t, "old-zone", updatedNode.Labels["topology.kubernetes.io/zone"],
		"zone label should be kept when it does not match the nodepool name")
}

func TestRevertSuccessRemovesNodePoolZoneLabel(t *testing.T) {
	node := newNode("node-a", map[string]string{
		projectinfo.GetEdgeWorkerLabelKey(): "true",
		"topology.kubernetes.io/zone":       "pool-a",
	}, true, newNodeCondition(reasonReverting, corev1.ConditionFalse))
	job := newConversionJobForTest(t, actionRevert, "node-a")
	job.Status.Conditions = []batchv1.JobCondition{{
		Type:   batchv1.JobComplete,
		Status: corev1.ConditionTrue,
	}}
	job.Status.Succeeded = 1

	r, cli := newReconcilerForTest(t, node, job, newEdgeNodePool("pool-a"))

	_, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Name: "node-a"}})
	require.NoError(t, err)

	updatedNode := &corev1.Node{}
	require.NoError(t, cli.Get(context.Background(), types.NamespacedName{Name: "node-a"}, updatedNode))
	assert.NotContains(t, updatedNode.Labels, "topology.kubernetes.io/zone",
		"nodepool zone label should be removed after revert")
}

func TestRevertSuccessKeepsNonNodePoolZoneLabel(t *testing.T) {
	node := newNode("node-a", map[string]string{
		projectinfo.GetEdgeWorkerLabelKey(): "true",
		"topology.kubernetes.io/zone":       "old-zone",
	}, true, newNodeCondition(reasonReverting, corev1.ConditionFalse))
	job := newConversionJobForTest(t, actionRevert, "node-a")
	job.Status.Conditions = []batchv1.JobCondition{{
		Type:   batchv1.JobComplete,
		Status: corev1.ConditionTrue,
	}}
	job.Status.Succeeded = 1

	r, cli := newReconcilerForTest(t, node, job, newEdgeNodePool("pool-a"))

	_, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Name: "node-a"}})
	require.NoError(t, err)

	updatedNode := &corev1.Node{}
	require.NoError(t, cli.Get(context.Background(), types.NamespacedName{Name: "node-a"}, updatedNode))
	assert.Equal(t, "old-zone", updatedNode.Labels["topology.kubernetes.io/zone"],
		"non-nodepool zone label should be kept after revert")
}
