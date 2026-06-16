/*
 Licensed to the Apache Software Foundation (ASF) under one
 or more contributor license agreements.  See the NOTICE file
 distributed with this work for additional information
 regarding copyright ownership.  The ASF licenses this file
 to you under the Apache License, Version 2.0 (the
 "License"); you may not use this file except in compliance
 with the License.  You may obtain a copy of the License at

     http://www.apache.org/licenses/LICENSE-2.0

 Unless required by applicable law or agreed to in writing, software
 distributed under the License is distributed on an "AS IS" BASIS,
 WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 See the License for the specific language governing permissions and
 limitations under the License.
*/

package dra

import (
	"errors"
	"strings"
	"testing"

	"gotest.tools/v3/assert"
	v1 "k8s.io/api/core/v1"
	resourceapi "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/apache/yunikorn-k8shim/pkg/conf"
	"github.com/apache/yunikorn-scheduler-interface/lib/go/si"
)

const (
	nvidiaClass        = "gpu.nvidia.com"
	nvidiaResource     = "dra.yunikorn.apache.org/gpu.nvidia.com"
	nvidiaA100Class    = "a100.gpu.nvidia.com"
	nvidiaA100Resource = "dra.yunikorn.apache.org/a100.gpu.nvidia.com"
	nvidiaH100Class    = "h100.gpu.nvidia.com"
	nvidiaH100Resource = "dra.yunikorn.apache.org/h100.gpu.nvidia.com"
)

func TestAddPodResourceClaimsFromTemplate(t *testing.T) {
	template := resourceClaimTemplate("default", "gpu-claim",
		deviceRequest("gpu", nvidiaClass, 2),
		deviceRequest("mig", "mig.nvidia.com", 0),
	)
	pod := podWithTemplate("default", "gpu-claim")
	res, err := AddPodResourceClaims(pod, &si.Resource{Resources: map[string]*si.Quantity{"pods": {Value: 1}}}, conf.DRAConfig{
		Enabled: true,
		DeviceClassMappings: []conf.DRADeviceClassMapping{
			{DeviceClassName: nvidiaClass, ResourceName: nvidiaResource},
			{DeviceClassName: "mig.nvidia.com", ResourceName: "dra.yunikorn.apache.org/mig.nvidia.com"},
		},
	}, func(namespace, name string) (*resourceapi.ResourceClaimTemplate, error) {
		assert.Equal(t, namespace, "default")
		assert.Equal(t, name, "gpu-claim")
		return template, nil
	}, nil)

	assert.NilError(t, err)
	assert.Equal(t, res.Resources["pods"].Value, int64(1))
	assert.Equal(t, res.Resources[nvidiaResource].Value, int64(2))
	assert.Equal(t, res.Resources["dra.yunikorn.apache.org/mig.nvidia.com"].Value, int64(1))
}

func TestAddPodResourceClaimsFailsClosedForUnsupportedShapes(t *testing.T) {
	pod := podWithTemplate("default", "gpu-claim")
	template := resourceClaimTemplate("default", "gpu-claim", resourceapi.DeviceRequest{
		Name: "gpu",
		FirstAvailable: []resourceapi.DeviceSubRequest{{
			Name:            "fallback",
			DeviceClassName: nvidiaClass,
			Count:           1,
		}},
	})

	_, err := AddPodResourceClaims(pod, &si.Resource{Resources: map[string]*si.Quantity{}}, conf.DRAConfig{
		Enabled: true,
		DeviceClassMappings: []conf.DRADeviceClassMapping{{
			DeviceClassName: nvidiaClass,
			ResourceName:    nvidiaResource,
		}},
	}, func(_, _ string) (*resourceapi.ResourceClaimTemplate, error) {
		return template, nil
	}, nil)

	assert.ErrorContains(t, err, "FirstAvailable")
}

func TestAddPodResourceClaimsRejectsMissingMapping(t *testing.T) {
	pod := podWithTemplate("default", "gpu-claim")
	_, err := AddPodResourceClaims(pod, &si.Resource{Resources: map[string]*si.Quantity{}}, conf.DRAConfig{Enabled: true}, func(_, _ string) (*resourceapi.ResourceClaimTemplate, error) {
		return resourceClaimTemplate("default", "gpu-claim", deviceRequest("gpu", nvidiaClass, 1)), nil
	}, nil)
	assert.ErrorContains(t, err, "no DRA deviceClassMapping")
}

func TestAddPodResourceClaimsFromDirectClaim(t *testing.T) {
	claimName := "direct-claim"
	claim := resourceClaim("default", claimName,
		deviceRequest("gpu", nvidiaClass, 2),
		deviceRequest("mig", "mig.nvidia.com", 0),
	)
	pod := podWithClaim("default", "pod", "pod-uid", claimName)
	res, err := AddPodResourceClaims(pod, &si.Resource{Resources: map[string]*si.Quantity{"pods": {Value: 1}}}, conf.DRAConfig{
		Enabled: true,
		DeviceClassMappings: []conf.DRADeviceClassMapping{
			{DeviceClassName: nvidiaClass, ResourceName: nvidiaResource},
			{DeviceClassName: "mig.nvidia.com", ResourceName: "dra.yunikorn.apache.org/mig.nvidia.com"},
		},
	}, nil, func(namespace, name string) (*resourceapi.ResourceClaim, error) {
		assert.Equal(t, namespace, "default")
		assert.Equal(t, name, claimName)
		return claim, nil
	})

	assert.NilError(t, err)
	assert.Equal(t, res.Resources["pods"].Value, int64(1))
	assert.Equal(t, res.Resources[nvidiaResource].Value, int64(2))
	assert.Equal(t, res.Resources["dra.yunikorn.apache.org/mig.nvidia.com"].Value, int64(1))
}

func TestAddPodResourceClaimsFromMixedTemplateAndDirectClaim(t *testing.T) {
	templateName := "template-claim"
	claimName := "direct-claim"
	pod := podWithTemplate("default", templateName)
	pod.Spec.ResourceClaims = append(pod.Spec.ResourceClaims, v1.PodResourceClaim{
		Name:              "direct-gpu",
		ResourceClaimName: &claimName,
	})
	res, err := AddPodResourceClaims(pod, &si.Resource{Resources: map[string]*si.Quantity{}}, conf.DRAConfig{
		Enabled: true,
		DeviceClassMappings: []conf.DRADeviceClassMapping{{
			DeviceClassName: nvidiaClass,
			ResourceName:    nvidiaResource,
		}},
	}, func(namespace, name string) (*resourceapi.ResourceClaimTemplate, error) {
		assert.Equal(t, namespace, "default")
		assert.Equal(t, name, templateName)
		return resourceClaimTemplate(namespace, name, deviceRequest("gpu", nvidiaClass, 1)), nil
	}, func(namespace, name string) (*resourceapi.ResourceClaim, error) {
		assert.Equal(t, namespace, "default")
		assert.Equal(t, name, claimName)
		return resourceClaim(namespace, name, deviceRequest("gpu", nvidiaClass, 2)), nil
	})

	assert.NilError(t, err)
	assert.Equal(t, res.Resources[nvidiaResource].Value, int64(3))
}

func TestAddPodResourceClaimsRejectsMissingDirectClaim(t *testing.T) {
	pod := podWithClaim("default", "pod", "pod-uid", "missing-claim")
	_, err := AddPodResourceClaims(pod, &si.Resource{Resources: map[string]*si.Quantity{}}, conf.DRAConfig{
		Enabled: true,
		DeviceClassMappings: []conf.DRADeviceClassMapping{{
			DeviceClassName: nvidiaClass,
			ResourceName:    nvidiaResource,
		}},
	}, nil, func(_, _ string) (*resourceapi.ResourceClaim, error) {
		return nil, errors.New("not found")
	})

	assert.ErrorContains(t, err, "failed to get ResourceClaim")
}

func TestAddPodResourceClaimsRejectsDirectClaimReservedForAnotherPod(t *testing.T) {
	claimName := "direct-claim"
	pod := podWithClaim("default", "pod", "pod-uid", claimName)
	claim := resourceClaim("default", claimName, deviceRequest("gpu", nvidiaClass, 1))
	claim.Status.ReservedFor = []resourceapi.ResourceClaimConsumerReference{podReservation("other-pod", "other-uid")}

	_, err := AddPodResourceClaims(pod, &si.Resource{Resources: map[string]*si.Quantity{}}, conf.DRAConfig{
		Enabled: true,
		DeviceClassMappings: []conf.DRADeviceClassMapping{{
			DeviceClassName: nvidiaClass,
			ResourceName:    nvidiaResource,
		}},
	}, nil, func(_, _ string) (*resourceapi.ResourceClaim, error) {
		return claim, nil
	})

	assert.ErrorContains(t, err, "reserved for another consumer")
}

func TestAddPodResourceClaimsRejectsSharedDirectClaim(t *testing.T) {
	claimName := "direct-claim"
	pod := podWithClaim("default", "pod", "pod-uid", claimName)
	claim := resourceClaim("default", claimName, deviceRequest("gpu", nvidiaClass, 1))
	claim.Status.ReservedFor = []resourceapi.ResourceClaimConsumerReference{
		podReservation("pod", "pod-uid"),
		podReservation("other-pod", "other-uid"),
	}

	_, err := AddPodResourceClaims(pod, &si.Resource{Resources: map[string]*si.Quantity{}}, conf.DRAConfig{
		Enabled: true,
		DeviceClassMappings: []conf.DRADeviceClassMapping{{
			DeviceClassName: nvidiaClass,
			ResourceName:    nvidiaResource,
		}},
	}, nil, func(_, _ string) (*resourceapi.ResourceClaim, error) {
		return claim, nil
	})

	assert.ErrorContains(t, err, "shared ResourceClaim")
}

func TestAddPodResourceClaimsAcceptsDirectClaimReservedForPod(t *testing.T) {
	claimName := "direct-claim"
	pod := podWithClaim("default", "pod", "pod-uid", claimName)
	claim := resourceClaim("default", claimName, deviceRequest("gpu", nvidiaClass, 1))
	claim.Status.ReservedFor = []resourceapi.ResourceClaimConsumerReference{podReservation("pod", "pod-uid")}

	res, err := AddPodResourceClaims(pod, &si.Resource{Resources: map[string]*si.Quantity{}}, conf.DRAConfig{
		Enabled: true,
		DeviceClassMappings: []conf.DRADeviceClassMapping{{
			DeviceClassName: nvidiaClass,
			ResourceName:    nvidiaResource,
		}},
	}, nil, func(_, _ string) (*resourceapi.ResourceClaim, error) {
		return claim, nil
	})

	assert.NilError(t, err)
	assert.Equal(t, res.Resources[nvidiaResource].Value, int64(1))
}

func TestAddNodeDeviceClassCapacity(t *testing.T) {
	nodeName := "node-a"
	allNodes := true
	base := &si.Resource{Resources: map[string]*si.Quantity{
		"cpu":            {Value: 4000},
		"memory":         {Value: 16 * 1024 * 1024 * 1024},
		"nvidia.com/gpu": {Value: 8},
	}}
	res, err := AddNodeDeviceClassCapacity(&v1.Node{ObjectMeta: metav1.ObjectMeta{Name: nodeName}}, base, conf.DRAConfig{
		Enabled: true,
		DeviceClassMappings: []conf.DRADeviceClassMapping{
			{DeviceClassName: nvidiaA100Class, ResourceName: nvidiaA100Resource},
			{DeviceClassName: nvidiaH100Class, ResourceName: nvidiaH100Resource},
		},
	}, []*resourceapi.DeviceClass{
		deviceClass(nvidiaA100Class, `device.driver == "gpu.nvidia.com" && device.attributes["gpu.nvidia.com"].product == "A100"`),
		deviceClass(nvidiaH100Class, `device.driver == "gpu.nvidia.com" && device.attributes["gpu.nvidia.com"].product == "H100"`),
	}, []*resourceapi.ResourceSlice{{
		ObjectMeta: metav1.ObjectMeta{Name: "gpu-slice"},
		Spec: resourceapi.ResourceSliceSpec{
			Driver:   "gpu.nvidia.com",
			AllNodes: &allNodes,
			Pool: resourceapi.ResourcePool{
				Name:               "gpu-pool",
				Generation:         1,
				ResourceSliceCount: 1,
			},
			Devices: []resourceapi.Device{
				device("gpu-0", "A100"),
				device("gpu-1", "A100"),
				device("gpu-2", "H100"),
			},
		},
	}})

	assert.NilError(t, err)
	assert.Equal(t, res.Resources[nvidiaA100Resource].Value, int64(2))
	assert.Equal(t, res.Resources[nvidiaH100Resource].Value, int64(1))
	assert.Equal(t, res.Resources["nvidia.com/gpu"].Value, int64(8))
}

func TestAddNodeDeviceClassCapacitySkipsUnsupportedSharedDevices(t *testing.T) {
	allNodes := true
	shared := true
	res, err := AddNodeDeviceClassCapacity(&v1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node-a"}}, &si.Resource{Resources: map[string]*si.Quantity{}}, conf.DRAConfig{
		Enabled: true,
		DeviceClassMappings: []conf.DRADeviceClassMapping{{
			DeviceClassName: nvidiaClass,
			ResourceName:    nvidiaResource,
		}},
	}, []*resourceapi.DeviceClass{
		deviceClass(nvidiaClass, `device.driver == "gpu.nvidia.com"`),
	}, []*resourceapi.ResourceSlice{{
		ObjectMeta: metav1.ObjectMeta{Name: "gpu-slice"},
		Spec: resourceapi.ResourceSliceSpec{
			Driver:   "gpu.nvidia.com",
			AllNodes: &allNodes,
			Pool: resourceapi.ResourcePool{
				Name:               "gpu-pool",
				Generation:         1,
				ResourceSliceCount: 1,
			},
			Devices: []resourceapi.Device{{
				Name:                     "gpu-0",
				AllowMultipleAllocations: &shared,
			}},
		},
	}})

	assert.NilError(t, err)
	_, exists := res.Resources[nvidiaResource]
	assert.Assert(t, !exists)
}

func podWithTemplate(namespace, templateName string) *v1.Pod {
	return &v1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace,
			Name:      "pod",
		},
		Spec: v1.PodSpec{
			ResourceClaims: []v1.PodResourceClaim{{
				Name:                      "gpu",
				ResourceClaimTemplateName: &templateName,
			}},
		},
	}
}

func podWithClaim(namespace, name, uid, claimName string) *v1.Pod {
	return &v1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace,
			Name:      name,
			UID:       types.UID(uid),
		},
		Spec: v1.PodSpec{
			ResourceClaims: []v1.PodResourceClaim{{
				Name:              "gpu",
				ResourceClaimName: &claimName,
			}},
		},
	}
}

func resourceClaimTemplate(namespace, name string, requests ...resourceapi.DeviceRequest) *resourceapi.ResourceClaimTemplate {
	return &resourceapi.ResourceClaimTemplate{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace,
			Name:      name,
		},
		Spec: resourceapi.ResourceClaimTemplateSpec{
			Spec: resourceapi.ResourceClaimSpec{
				Devices: resourceapi.DeviceClaim{
					Requests: requests,
				},
			},
		},
	}
}

func resourceClaim(namespace, name string, requests ...resourceapi.DeviceRequest) *resourceapi.ResourceClaim {
	return &resourceapi.ResourceClaim{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace,
			Name:      name,
		},
		Spec: resourceapi.ResourceClaimSpec{
			Devices: resourceapi.DeviceClaim{
				Requests: requests,
			},
		},
	}
}

func podReservation(name, uid string) resourceapi.ResourceClaimConsumerReference {
	return resourceapi.ResourceClaimConsumerReference{
		Resource: "pods",
		Name:     name,
		UID:      types.UID(uid),
	}
}

func deviceRequest(name, class string, count int64) resourceapi.DeviceRequest {
	return resourceapi.DeviceRequest{
		Name: name,
		Exactly: &resourceapi.ExactDeviceRequest{
			DeviceClassName: class,
			Count:           count,
		},
	}
}

func deviceClass(name, expression string) *resourceapi.DeviceClass {
	return &resourceapi.DeviceClass{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: resourceapi.DeviceClassSpec{
			Selectors: []resourceapi.DeviceSelector{{
				CEL: &resourceapi.CELDeviceSelector{Expression: expression},
			}},
		},
	}
}

func device(name, product string) resourceapi.Device {
	return resourceapi.Device{
		Name: name,
		Attributes: map[resourceapi.QualifiedName]resourceapi.DeviceAttribute{
			"product": {
				StringValue: ptrString(product),
			},
		},
		Capacity: map[resourceapi.QualifiedName]resourceapi.DeviceCapacity{
			"memory": {
				Value: resource.MustParse(strings.TrimSpace("80Gi")),
			},
		},
	}
}

func ptrString(value string) *string {
	return &value
}
