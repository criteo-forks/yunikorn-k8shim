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
	"context"
	"fmt"

	v1 "k8s.io/api/core/v1"
	resourceapi "k8s.io/api/resource/v1"
	corev1helpers "k8s.io/component-helpers/scheduling/corev1"
	dracel "k8s.io/dynamic-resource-allocation/cel"

	"github.com/apache/yunikorn-k8shim/pkg/conf"
	"github.com/apache/yunikorn-scheduler-interface/lib/go/si"
)

func AddNodeDeviceClassCapacity(node *v1.Node, resource *si.Resource, draConfig conf.DRAConfig, deviceClasses []*resourceapi.DeviceClass, resourceSlices []*resourceapi.ResourceSlice) (*si.Resource, error) {
	if !draConfig.Enabled || node == nil || len(draConfig.DeviceClassMappings) == 0 || len(deviceClasses) == 0 || len(resourceSlices) == 0 {
		return resource, nil
	}
	if resource.Resources == nil {
		resource.Resources = make(map[string]*si.Quantity)
	}

	classes := make(map[string]*resourceapi.DeviceClass, len(deviceClasses))
	for _, class := range deviceClasses {
		if class != nil {
			classes[class.Name] = class
		}
	}

	celCache := dracel.NewCache(32, dracel.Features{})
	for _, mapping := range draConfig.DeviceClassMappings {
		class := classes[mapping.DeviceClassName]
		if class == nil {
			continue
		}
		count, err := countMatchingDevices(node, class, resourceSlices, celCache)
		if err != nil {
			return resource, fmt.Errorf("failed to count DRA devices for DeviceClass %s: %w", class.Name, err)
		}
		if count > 0 {
			addResource(resource, mapping.ResourceName, count)
		}
	}

	return resource, nil
}

func countMatchingDevices(node *v1.Node, class *resourceapi.DeviceClass, resourceSlices []*resourceapi.ResourceSlice, celCache *dracel.Cache) (int64, error) {
	var count int64
	for _, slice := range resourceSlices {
		if slice == nil {
			continue
		}
		if isUnsupportedPartitionableSlice(slice) {
			continue
		}
		sliceMatches, err := sliceMatchesNode(node, slice)
		if err != nil {
			return 0, err
		}
		if !sliceMatches {
			continue
		}
		for i := range slice.Spec.Devices {
			device := &slice.Spec.Devices[i]
			if isUnsupportedSharedDevice(device) {
				continue
			}
			matches, err := deviceMatchesClass(context.Background(), slice.Spec.Driver, device, class, celCache)
			if err != nil {
				return 0, err
			}
			if matches {
				count++
			}
		}
	}
	return count, nil
}

func isUnsupportedPartitionableSlice(slice *resourceapi.ResourceSlice) bool {
	return slice.Spec.PerDeviceNodeSelection != nil && *slice.Spec.PerDeviceNodeSelection
}

func isUnsupportedSharedDevice(device *resourceapi.Device) bool {
	return len(device.ConsumesCounters) > 0 || (device.AllowMultipleAllocations != nil && *device.AllowMultipleAllocations)
}

func sliceMatchesNode(node *v1.Node, slice *resourceapi.ResourceSlice) (bool, error) {
	switch {
	case slice.Spec.NodeName != nil:
		return *slice.Spec.NodeName == node.Name, nil
	case slice.Spec.AllNodes != nil:
		return *slice.Spec.AllNodes, nil
	case slice.Spec.NodeSelector != nil:
		return corev1helpers.MatchNodeSelectorTerms(node, slice.Spec.NodeSelector)
	default:
		return false, nil
	}
}

func deviceMatchesClass(ctx context.Context, driver string, device *resourceapi.Device, class *resourceapi.DeviceClass, celCache *dracel.Cache) (bool, error) {
	for i, selector := range class.Spec.Selectors {
		if selector.CEL == nil {
			return false, fmt.Errorf("unsupported selector type at index %d", i)
		}
		expr := celCache.GetOrCompile(selector.CEL.Expression)
		if expr.Error != nil {
			return false, fmt.Errorf("selector %d compile error: %s", i, expr.Error.Error())
		}
		matches, _, err := expr.DeviceMatches(ctx, dracel.Device{
			Driver:                   driver,
			AllowMultipleAllocations: device.AllowMultipleAllocations,
			Attributes:               device.Attributes,
			Capacity:                 device.Capacity,
		})
		if err != nil {
			return false, fmt.Errorf("selector %d runtime error: %w", i, err)
		}
		if !matches {
			return false, nil
		}
	}
	return true, nil
}
