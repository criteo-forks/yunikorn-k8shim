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
	"fmt"

	v1 "k8s.io/api/core/v1"
	resourceapi "k8s.io/api/resource/v1"

	"github.com/apache/yunikorn-k8shim/pkg/conf"
	"github.com/apache/yunikorn-scheduler-interface/lib/go/si"
)

type ResourceClaimTemplateGetter func(namespace, name string) (*resourceapi.ResourceClaimTemplate, error)
type ResourceClaimGetter func(namespace, name string) (*resourceapi.ResourceClaim, error)

const UnsupportedResourceName = "dra.yunikorn.apache.org/unsupported"

func MarkUnsupported(resource *si.Resource) *si.Resource {
	if resource.Resources == nil {
		resource.Resources = make(map[string]*si.Quantity)
	}
	addResource(resource, UnsupportedResourceName, 1)
	return resource
}

func AddPodResourceClaims(pod *v1.Pod, resource *si.Resource, draConfig conf.DRAConfig, getTemplate ResourceClaimTemplateGetter, getClaim ResourceClaimGetter) (*si.Resource, error) {
	if !draConfig.Enabled || len(pod.Spec.ResourceClaims) == 0 {
		return resource, nil
	}
	if resource.Resources == nil {
		resource.Resources = make(map[string]*si.Quantity)
	}
	for _, claim := range pod.Spec.ResourceClaims {
		if claim.ResourceClaimName != nil && claim.ResourceClaimTemplateName != nil {
			return resource, fmt.Errorf("DRA pod resource claim cannot use both ResourceClaimName and ResourceClaimTemplateName: %s", claim.Name)
		}
		if claim.ResourceClaimName != nil {
			if getClaim == nil {
				return resource, fmt.Errorf("DRA ResourceClaim lister is not available")
			}
			directClaim, err := getClaim(pod.Namespace, *claim.ResourceClaimName)
			if err != nil {
				return resource, fmt.Errorf("failed to get ResourceClaim %s/%s: %w", pod.Namespace, *claim.ResourceClaimName, err)
			}
			if err := validateExclusiveClaimForPod(pod, directClaim); err != nil {
				return resource, err
			}
			if err := addClaimSpec(resource, draConfig, directClaim.Spec); err != nil {
				return resource, fmt.Errorf("failed to account ResourceClaim %s/%s: %w", directClaim.Namespace, directClaim.Name, err)
			}
			continue
		}
		if claim.ResourceClaimTemplateName != nil {
			if getTemplate == nil {
				return resource, fmt.Errorf("DRA ResourceClaimTemplate lister is not available")
			}
			template, err := getTemplate(pod.Namespace, *claim.ResourceClaimTemplateName)
			if err != nil {
				return resource, fmt.Errorf("failed to get ResourceClaimTemplate %s/%s: %w", pod.Namespace, *claim.ResourceClaimTemplateName, err)
			}
			if err := addClaimSpec(resource, draConfig, template.Spec.Spec); err != nil {
				return resource, fmt.Errorf("failed to account ResourceClaimTemplate %s/%s: %w", template.Namespace, template.Name, err)
			}
			continue
		}
		return resource, fmt.Errorf("DRA pod resource claim has no ResourceClaimName or ResourceClaimTemplateName: %s", claim.Name)
	}
	return resource, nil
}

func validateExclusiveClaimForPod(pod *v1.Pod, claim *resourceapi.ResourceClaim) error {
	switch len(claim.Status.ReservedFor) {
	case 0:
		return nil
	case 1:
		if isPodReservation(pod, claim.Status.ReservedFor[0]) {
			return nil
		}
		return fmt.Errorf("ResourceClaim %s/%s is reserved for another consumer", claim.Namespace, claim.Name)
	default:
		return fmt.Errorf("shared ResourceClaim %s/%s is not supported for DRA accounting", claim.Namespace, claim.Name)
	}
}

func isPodReservation(pod *v1.Pod, reservation resourceapi.ResourceClaimConsumerReference) bool {
	return reservation.APIGroup == "" &&
		reservation.Resource == "pods" &&
		reservation.Name == pod.Name &&
		reservation.UID == pod.UID
}

func addClaimSpec(resource *si.Resource, draConfig conf.DRAConfig, spec resourceapi.ResourceClaimSpec) error {
	devices := spec.Devices
	if len(devices.Constraints) > 0 {
		return fmt.Errorf("DRA device constraints are not supported for queue accounting")
	}
	if len(devices.Config) > 0 {
		return fmt.Errorf("DRA device config is not supported for queue accounting")
	}
	for _, request := range devices.Requests {
		if len(request.FirstAvailable) > 0 {
			return fmt.Errorf("DRA FirstAvailable requests are not supported for queue accounting: %s", request.Name)
		}
		if request.Exactly == nil {
			return fmt.Errorf("DRA request must use exactly for queue accounting: %s", request.Name)
		}
		if err := addExactRequest(resource, draConfig, request.Name, request.Exactly); err != nil {
			return err
		}
	}
	return nil
}

func addExactRequest(resource *si.Resource, draConfig conf.DRAConfig, requestName string, request *resourceapi.ExactDeviceRequest) error {
	if len(request.Selectors) > 0 {
		return fmt.Errorf("DRA per-request selectors are not supported for queue accounting: %s", requestName)
	}
	if request.AdminAccess != nil && *request.AdminAccess {
		return fmt.Errorf("DRA adminAccess is not supported for queue accounting: %s", requestName)
	}
	if len(request.Tolerations) > 0 {
		return fmt.Errorf("DRA device tolerations are not supported for queue accounting: %s", requestName)
	}
	if request.Capacity != nil {
		return fmt.Errorf("DRA consumable capacity is not supported for queue accounting: %s", requestName)
	}
	if request.AllocationMode != "" && request.AllocationMode != resourceapi.DeviceAllocationModeExactCount {
		return fmt.Errorf("DRA allocation mode %q is not supported for queue accounting: %s", request.AllocationMode, requestName)
	}
	count := request.Count
	if count == 0 {
		count = 1
	}
	if count < 0 {
		return fmt.Errorf("DRA request count must be positive: %s", requestName)
	}
	resourceName, ok := draConfig.ResourceNameForDeviceClass(request.DeviceClassName)
	if !ok {
		return fmt.Errorf("no DRA deviceClassMapping for %s", request.DeviceClassName)
	}
	addResource(resource, resourceName, count)
	return nil
}

func addResource(resource *si.Resource, resourceName string, value int64) {
	if current, ok := resource.Resources[resourceName]; ok {
		current.Value += value
		return
	}
	resource.Resources[resourceName] = &si.Quantity{Value: value}
}
