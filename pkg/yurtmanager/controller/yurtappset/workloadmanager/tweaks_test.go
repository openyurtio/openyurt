/*
Copyright 2024 The OpenYurt Authors.

Licensed under the Apache License, Version 2.0 (the License);
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an AS IS BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package workloadmanager

import (
	"testing"

	"github.com/stretchr/testify/assert"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/scale/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/openyurtio/openyurt/pkg/apis"
	"github.com/openyurtio/openyurt/pkg/apis/apps"
	"github.com/openyurtio/openyurt/pkg/apis/apps/v1beta1"
	"github.com/openyurtio/openyurt/pkg/apis/apps/v1beta2"
)

var (
	itemReplicas int32 = 3
	fakeScheme         = newOpenYurtScheme()
)

func newOpenYurtScheme() *runtime.Scheme {
	myScheme := runtime.NewScheme()

	apis.AddToScheme(myScheme)
	scheme.AddToScheme(myScheme)
	appsv1.AddToScheme(myScheme)

	return myScheme
}

var testDeployment = &appsv1.Deployment{
	ObjectMeta: metav1.ObjectMeta{
		Name:      "test",
		Namespace: "default",
	},
	Spec: appsv1.DeploymentSpec{
		Replicas: &itemReplicas,
		Selector: &metav1.LabelSelector{
			MatchLabels: map[string]string{
				"app": "test",
			},
		},
		Strategy: appsv1.DeploymentStrategy{
			Type: appsv1.RollingUpdateDeploymentStrategyType,
		},
		Template: corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{
				Labels: map[string]string{
					"app": "test",
				},
			},
			Spec: corev1.PodSpec{
				InitContainers: []corev1.Container{
					{
						Name:  "initContainer",
						Image: "initOld",
					},
				},
				Containers: []corev1.Container{
					{
						Name:  "nginx",
						Image: "nginx",
					},
				},
				Volumes: []corev1.Volume{
					{
						Name: "config",
						VolumeSource: corev1.VolumeSource{
							ConfigMap: &corev1.ConfigMapVolumeSource{
								LocalObjectReference: corev1.LocalObjectReference{
									Name: "configMapSource",
								},
							},
						},
					},
				},
			},
		},
	},
}

var testStatefulSet = &appsv1.StatefulSet{
	ObjectMeta: metav1.ObjectMeta{
		Name:      "test",
		Namespace: "default",
	},
	Spec: appsv1.StatefulSetSpec{
		Replicas: &itemReplicas,
		Selector: &metav1.LabelSelector{
			MatchLabels: map[string]string{
				"app": "test",
			},
		},
		ServiceName: "test-service",
		Template: corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{
				Labels: map[string]string{
					"app": "test",
				},
			},
			Spec: corev1.PodSpec{
				InitContainers: []corev1.Container{
					{
						Name:  "initContainer",
						Image: "initOld",
					},
				},
				Containers: []corev1.Container{
					{
						Name:  "nginx",
						Image: "nginx",
					},
				},
			},
		},
	},
}

func TestGetNodePoolTweaksFromYurtAppSet(t *testing.T) {
	type args struct {
		cli          client.Client
		nodepoolName string
		yas          *v1beta1.YurtAppSet
	}
	tests := []struct {
		name    string
		args    args
		want    []*v1beta1.Tweaks
		wantErr bool
	}{
		// Test case 1
		{
			name: "nodepool matches yurtappset",
			args: args{
				cli: fake.NewClientBuilder().WithScheme(fakeScheme).WithObjects(
					&v1beta2.NodePool{ObjectMeta: metav1.ObjectMeta{
						Name: "test-nodepool",
					}},
					&v1beta1.YurtAppSet{
						Spec: v1beta1.YurtAppSetSpec{
							Workload: v1beta1.Workload{
								WorkloadTweaks: []v1beta1.WorkloadTweak{
									{
										Pools: []string{"test-nodepool"},
										Tweaks: v1beta1.Tweaks{
											Replicas: &itemReplicas,
										},
									},
								},
							},
						}},
				).Build(),
				nodepoolName: "test-nodepool",
				yas: &v1beta1.YurtAppSet{
					Spec: v1beta1.YurtAppSetSpec{
						Workload: v1beta1.Workload{
							WorkloadTweaks: []v1beta1.WorkloadTweak{
								{
									Pools: []string{"test-nodepool"},
									Tweaks: v1beta1.Tweaks{
										Replicas: &itemReplicas,
									},
								},
							},
						},
					},
				},
			},
			want: []*v1beta1.Tweaks{
				{Replicas: &itemReplicas},
			},
			wantErr: false,
		},
		// Test case 2
		{
			name: "no nodepool selector or pools specified",
			args: args{
				cli: fake.NewClientBuilder().WithScheme(fakeScheme).WithObjects(
					&v1beta2.NodePool{ObjectMeta: metav1.ObjectMeta{
						Name: "test-nodepool",
					}},
					&v1beta1.YurtAppSet{
						Spec: v1beta1.YurtAppSetSpec{},
					},
				).Build(),
				nodepoolName: "test-nodepool",
				yas: &v1beta1.YurtAppSet{
					Spec: v1beta1.YurtAppSetSpec{},
				},
			},
			want:    []*v1beta1.Tweaks{},
			wantErr: false,
		},
		// Test case 3
		{
			name: "nodepool selector match",
			args: args{
				cli: fake.NewClientBuilder().WithScheme(fakeScheme).WithObjects(
					&v1beta2.NodePool{
						ObjectMeta: metav1.ObjectMeta{
							Name: "test-nodepool",
							Labels: map[string]string{
								"app": "test-nodepool",
							},
						},
					},
					&v1beta1.YurtAppSet{
						Spec: v1beta1.YurtAppSetSpec{
							Workload: v1beta1.Workload{
								WorkloadTweaks: []v1beta1.WorkloadTweak{
									{
										NodePoolSelector: &metav1.LabelSelector{
											MatchLabels: map[string]string{
												"app": "test-nodepool",
											},
										},
										Tweaks: v1beta1.Tweaks{
											Replicas: &itemReplicas,
										},
									},
								},
							},
						},
					},
				).Build(),
				nodepoolName: "test-nodepool",
				yas: &v1beta1.YurtAppSet{
					Spec: v1beta1.YurtAppSetSpec{
						Workload: v1beta1.Workload{
							WorkloadTweaks: []v1beta1.WorkloadTweak{
								{
									NodePoolSelector: &metav1.LabelSelector{
										MatchLabels: map[string]string{
											"app": "test-nodepool",
										},
									},
									Tweaks: v1beta1.Tweaks{
										Replicas: &itemReplicas,
									},
								},
							},
						},
					},
				},
			},
			want: []*v1beta1.Tweaks{
				{Replicas: &itemReplicas},
			},
			wantErr: false,
		},
		// Test case 4
		{
			name: "no nodepools",
			args: args{
				cli: fake.NewClientBuilder().WithScheme(fakeScheme).WithObjects(
					&v1beta1.YurtAppSet{
						Spec: v1beta1.YurtAppSetSpec{},
					},
				).Build(),
				nodepoolName: "test-nodepool",
				yas: &v1beta1.YurtAppSet{
					Spec: v1beta1.YurtAppSetSpec{},
				},
			},
			want:    []*v1beta1.Tweaks{},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := GetNodePoolTweaksFromYurtAppSet(tt.args.cli, tt.args.nodepoolName, tt.args.yas)
			if (err != nil) != tt.wantErr {
				t.Errorf("GetNodePoolTweaksFromYurtAppSet() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !assert.Equal(t, tt.want, got) {
				t.Errorf("GetNodePoolTweaksFromYurtAppSet() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestApplyBasicTweaksToDeployment(t *testing.T) {
	var targetReplicas int32 = 2
	items := []*v1beta1.Tweaks{
		{
			ContainerImages: []v1beta1.ContainerImage{
				{
					Name:        "nginx",
					TargetImage: "nginx-test",
				},
				{
					Name:        "initContainer",
					TargetImage: "initNew",
				},
			},
			Replicas: &targetReplicas,
		},
	}
	applyBasicTweaksToDeployment(testDeployment, items)
	assert.Equal(t, "nginx-test", testDeployment.Spec.Template.Spec.Containers[0].Image)
	assert.Equal(t, "initNew", testDeployment.Spec.Template.Spec.InitContainers[0].Image)
	assert.Equal(t, targetReplicas, *testDeployment.Spec.Replicas)

	applyBasicTweaksToStatefulSet(testStatefulSet, items)
	assert.Equal(t, "nginx-test", testStatefulSet.Spec.Template.Spec.Containers[0].Image)
	assert.Equal(t, "initNew", testStatefulSet.Spec.Template.Spec.InitContainers[0].Image)
	assert.Equal(t, targetReplicas, *testStatefulSet.Spec.Replicas)
}

func TestApplyAdvancedTweaksToDeployment(t *testing.T) {
	patches := []v1beta1.Patch{
		{
			Operation: v1beta1.REPLACE,
			Path:      "/spec/template/spec/containers/0/image",
			Value: apiextensionsv1.JSON{
				Raw: []byte(`"tomcat:1.18"`),
			},
		},
		{
			Operation: v1beta1.ADD,
			Path:      "/spec/replicas",
			Value: apiextensionsv1.JSON{
				Raw: []byte("5"),
			},
		},
	}

	var initialReplicas int32 = 2
	var testPatchDeployment = &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test",
			Namespace: "default",
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: "apps.openyurt.io/v1alpha1",
				Kind:       "YurtAppSet",
				Name:       "yurtappset-patch",
			}},
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &initialReplicas,
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{
					"app": "test",
				},
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app": "test",
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name:  "nginx",
							Image: "nginx",
						},
					},
				},
			},
		},
	}

	// apply no patches
	testPatchDeploymentCopy := testPatchDeployment.DeepCopy()
	applyAdvancedTweaksToDeployment(testPatchDeploymentCopy, []*v1beta1.Tweaks{})
	assert.Equal(t, testPatchDeploymentCopy, testPatchDeployment)

	// apply patches
	applyAdvancedTweaksToDeployment(testPatchDeployment, []*v1beta1.Tweaks{
		{Patches: patches},
	})
	assert.Equal(t, "tomcat:1.18", testPatchDeployment.Spec.Template.Spec.Containers[0].Image)
}

func TestApplyAdvancedTweaksToStatefulSet(t *testing.T) {
	patches := []v1beta1.Patch{
		{
			Operation: v1beta1.REPLACE,
			Path:      "/spec/template/spec/containers/0/image",
			Value: apiextensionsv1.JSON{
				Raw: []byte(`"tomcat:1.18"`),
			},
		},
		{
			Operation: v1beta1.ADD,
			Path:      "/spec/template/spec/volumes",
			Value: apiextensionsv1.JSON{
				Raw: []byte(`[{"name": "foo", "configMap": {"name": "{{nodepool-name}}-configmap"}}]`),
			},
		},
	}

	var replicas int32 = 2
	var testPatchStatefulSet = &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test",
			Namespace: "default",
			Labels: map[string]string{
				apps.PoolNameLabelKey: "test-nodepool",
			},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: "apps.openyurt.io/v1beta1",
				Kind:       "YurtAppSet",
				Name:       "yurtappset-patch",
			}},
		},
		Spec: appsv1.StatefulSetSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{
					"app": "test",
				},
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app": "test",
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name:  "nginx",
							Image: "nginx",
						},
					},
				},
			},
		},
	}

	// apply no patches
	testPatchStatefulSetCopy := testPatchStatefulSet.DeepCopy()
	if err := applyAdvancedTweaksToStatefulSet(testPatchStatefulSetCopy, []*v1beta1.Tweaks{}); err != nil {
		t.Errorf("applyAdvancedTweaksToStatefulSet() error = %v", err)
	}
	assert.Equal(t, testPatchStatefulSetCopy, testPatchStatefulSet)

	// apply patches
	if err := applyAdvancedTweaksToStatefulSet(testPatchStatefulSet, []*v1beta1.Tweaks{
		{Patches: patches},
	}); err != nil {
		t.Errorf("applyAdvancedTweaksToStatefulSet() error = %v", err)
	}
	assert.Equal(t, "tomcat:1.18", testPatchStatefulSet.Spec.Template.Spec.Containers[0].Image)
	assert.Equal(t, "test-nodepool-configmap", testPatchStatefulSet.Spec.Template.Spec.Volumes[0].ConfigMap.Name)
}

func TestApplyTweaksToDeployment(t *testing.T) {
	type args struct {
		deployment *appsv1.Deployment
		tweaks     []*v1beta1.Tweaks
	}
	tests := []struct {
		name    string
		args    args
		wantErr bool
	}{
		{
			name: "Test case 1: BasicTweaks is not empty, AdvancedTweaks is empty.",
			args: args{
				deployment: &appsv1.Deployment{},
				tweaks: []*v1beta1.Tweaks{
					{
						ContainerImages: []v1beta1.ContainerImage{
							{
								Name:        "nginx",
								TargetImage: "nginx-test",
							},
							{
								Name:        "initContainer",
								TargetImage: "initNew",
							},
						},
					},
					{
						Replicas: &itemReplicas,
					},
				},
			},
			wantErr: false,
		},
		{
			name: "Test case 2: Both BasicTweaks and AdvancedTweaks are not empty.",
			args: args{
				deployment: &appsv1.Deployment{},
				tweaks: []*v1beta1.Tweaks{
					{
						ContainerImages: []v1beta1.ContainerImage{
							{
								Name:        "nginx",
								TargetImage: "nginx-test",
							},
							{
								Name:        "initContainer",
								TargetImage: "initNew",
							},
						},
					},
					{
						Replicas: &itemReplicas,
					},
					{
						Patches: []v1beta1.Patch{
							{
								Operation: v1beta1.REPLACE,
								Path:      "/spec/template/spec/containers/0/image",
								Value: apiextensionsv1.JSON{
									Raw: []byte(`"tomcat:1.18"`),
								},
							},
							{
								Operation: v1beta1.ADD,
								Path:      "/spec/replicas",
								Value: apiextensionsv1.JSON{
									Raw: []byte("5"),
								},
							},
						},
					},
				},
			},
			wantErr: true,
		},
		{
			name: "Test case 3: Both BasicTweaks and AdvancedTweaks are empty.",
			args: args{
				deployment: &appsv1.Deployment{},
				tweaks:     []*v1beta1.Tweaks{},
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ApplyTweaksToDeployment(tt.args.deployment, tt.args.tweaks)
			if (err != nil) != tt.wantErr {
				t.Errorf("ApplyTweaksToDeployment() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestApplyAdvancedTweaksRemoveAndMapReplace(t *testing.T) {
	t.Run("deployment remove and map replace", func(t *testing.T) {
		dep := testDeployment.DeepCopy()
		dep.Annotations = map[string]string{
			"keep":      "yes",
			"remove-me": "old",
		}
		dep.Spec.MinReadySeconds = 30
		dep.Spec.Template.Spec.Containers[0].Args = []string{"--debug"}

		tweaks := []*v1beta1.Tweaks{
			{
				Patches: []v1beta1.Patch{
					{
						Operation: v1beta1.REMOVE,
						Path:      "/metadata/annotations/remove-me",
					},
					{
						Operation: v1beta1.REMOVE,
						Path:      "/spec/minReadySeconds",
					},
					{
						Operation: v1beta1.REMOVE,
						Path:      "/spec/template/spec/containers/0/args",
					},
				},
			},
		}

		err := ApplyTweaksToDeployment(dep, tweaks)
		assert.NoError(t, err)
		assert.Equal(t, map[string]string{"keep": "yes"}, dep.Annotations)
		assert.Equal(t, int32(0), dep.Spec.MinReadySeconds)
		assert.Empty(t, dep.Spec.Template.Spec.Containers[0].Args)

		replaceTweaks := []*v1beta1.Tweaks{
			{
				Patches: []v1beta1.Patch{
					{
						Operation: v1beta1.REPLACE,
						Path:      "/metadata/annotations",
						Value: apiextensionsv1.JSON{
							Raw: []byte(`{"only":"new"}`),
						},
					},
				},
			},
		}
		err = ApplyTweaksToDeployment(dep, replaceTweaks)
		assert.NoError(t, err)
		assert.Equal(t, map[string]string{"only": "new"}, dep.Annotations)
	})

	t.Run("statefulset remove and map replace", func(t *testing.T) {
		sts := testStatefulSet.DeepCopy()
		sts.Annotations = map[string]string{
			"keep":      "yes",
			"remove-me": "old",
		}
		sts.Spec.MinReadySeconds = 30
		sts.Spec.Template.Spec.Containers[0].Args = []string{"--debug"}

		tweaks := []*v1beta1.Tweaks{
			{
				Patches: []v1beta1.Patch{
					{
						Operation: v1beta1.REMOVE,
						Path:      "/metadata/annotations/remove-me",
					},
					{
						Operation: v1beta1.REMOVE,
						Path:      "/spec/minReadySeconds",
					},
					{
						Operation: v1beta1.REMOVE,
						Path:      "/spec/template/spec/containers/0/args",
					},
				},
			},
		}

		err := ApplyTweaksToStatefulSet(sts, tweaks)
		assert.NoError(t, err)
		assert.Equal(t, map[string]string{"keep": "yes"}, sts.Annotations)
		assert.Equal(t, int32(0), sts.Spec.MinReadySeconds)
		assert.Empty(t, sts.Spec.Template.Spec.Containers[0].Args)

		replaceTweaks := []*v1beta1.Tweaks{
			{
				Patches: []v1beta1.Patch{
					{
						Operation: v1beta1.REPLACE,
						Path:      "/metadata/annotations",
						Value: apiextensionsv1.JSON{
							Raw: []byte(`{"only":"new"}`),
						},
					},
				},
			},
		}
		err = ApplyTweaksToStatefulSet(sts, replaceTweaks)
		assert.NoError(t, err)
		assert.Equal(t, map[string]string{"only": "new"}, sts.Annotations)
	})
}
