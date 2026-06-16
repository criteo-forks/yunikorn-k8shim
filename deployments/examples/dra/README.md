# NVIDIA GPU DRA example

This example shows how to account NVIDIA GPU DRA claims in YuniKorn without translating them to the legacy `nvidia.com/gpu` extended resource.

YuniKorn reads `dra.yaml` from the scheduler ConfigMap. `deviceClassMappings` map Kubernetes DRA `DeviceClass` names to normal YuniKorn resource keys. Queue capacity then uses those mapped keys:

```yaml
resources:
  max:
    "nvidia.com/gpu": 8
    "dra.yunikorn.apache.org/gpu.nvidia.com": 8
```

The legacy `nvidia.com/gpu` key remains separate for device-plugin nodes. DRA nodes get synthetic capacity from `ResourceSlice` inventory and DRA pods consume the mapped `dra.yunikorn.apache.org/*` resource from their `ResourceClaimTemplate` or direct `ResourceClaim`.

Phase-one support is intentionally narrow:

* `ResourceClaimTemplate` and exclusive direct `ResourceClaim` references.
* `devices.requests[].exactly` with `ExactCount` only.
* Different GPU types should be represented as different `DeviceClass` values when they need separate queue quota.
* Shared direct claims, `All`, `FirstAvailable`, per-request selectors, constraints, claim config, partitionable devices, and consumable capacity are rejected for queue accounting.

During migration, run NVIDIA DRA on a separate node pool from the legacy NVIDIA device plugin. Keep both queue resource keys while workloads move:

```yaml
resources:
  max:
    "nvidia.com/gpu": 8
    "dra.yunikorn.apache.org/gpu.nvidia.com": 8
```

Apply `yunikorn-configs.yaml` to enable DRA accounting, then apply `gpu-claim-template-and-pod.yaml` for a DRA workload.
