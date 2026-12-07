# SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
# SPDX-License-Identifier: Apache-2.0
#
# Dev environment: metaldhcp on a local kind cluster.
# Bring-up:  make tilt-up
# Manual trigger and observation are documented in dev/README.md.

allow_k8s_contexts("kind-metaldhcp")

# Use the local registry created by hack/kind-with-registry.sh when available.
reg_port = "5001"
reg_host = "localhost:%s" % reg_port
def image_ref(name):
    return "%s/%s" % (reg_host, name)

# --- CRDs (owned by metaldhcp) --------------------------------------------------
# Remove legacy CRD names from before the OOBSubnet→Subnet / DHCPLease→Lease rename.
local("kubectl delete crd dhcpleases.dhcp.metal.ironcore.dev oobsubnets.dhcp.metal.ironcore.dev --ignore-not-found", quiet=True)

# CRDs are included via --include-crds in the helm() call below.
# Naming them here enables resource_deps ordering on "crds".
k8s_resource(
    new_name="crds",
    objects=[
        "subnets.dhcp.metal.ironcore.dev:customresourcedefinition",
        "leases.dhcp.metal.ironcore.dev:customresourcedefinition",
    ],
)

# --- metaldhcp (built in-container from source) ---------------------------------
arch = str(local("go env GOARCH", quiet=True)).strip()
docker_build(
    image_ref("metaldhcp"),
    ".",
    dockerfile="Dockerfile.dev",
    build_args={"TARGETARCH": arch, "TARGETOS": "linux"},
    # Only the image build inputs — restricts both the build context and Tilt's file
    # watch, so editing chart/, openspec/, docs, or writing logs doesn't rebuild the
    # image. Chart changes still redeploy via the helm() watch below.
    only=[
        "go.mod", "go.sum", "main.go", "webhook.go",
        "cmd", "plugins", "internal", "api",
        "dev/ipxe-stub",
    ],
)
k8s_yaml(helm(
    "./chart/metaldhcp",
    values=["./dev/values.yaml"],
))
k8s_resource("metaldhcp", resource_deps=["crds"])
