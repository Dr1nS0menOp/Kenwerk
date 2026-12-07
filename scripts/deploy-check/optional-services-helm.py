# SPDX-License-Identifier: Apache-2.0
"""Checks the optional services of the rendered Helm chart against spec 115, D1 and D2.

Reads the output of helm template on standard input. Every Deployment labelled
kenwerk.io/optional-service must run apart: a NetworkPolicy that lets in only the app's pods
and lets nothing out, no service-account token, no service links, no host namespaces, not as
root, RuntimeDefault seccomp, read-only, no capabilities, no escalation, limits on memory and
CPU, and only memory-backed scratch folders of a fixed size.

    helm template ... | python3 optional-services-helm.py --expect 2

Prints each broken rule and exits 1 when there is one, or when fewer services are found than
--expect says.
"""

import argparse
import sys

import yaml

LABEL = "kenwerk.io/optional-service"
APP_COMPONENTS = {"api", "worker"}


def pod_problems(spec: dict) -> list[str]:
    """The rules of the pod itself."""
    problems = []
    if spec.get("automountServiceAccountToken") is not False:
        problems.append("mounts a service-account token")
    if spec.get("enableServiceLinks") is not False:
        problems.append("gets service links")
    for host in ("hostNetwork", "hostPID", "hostIPC"):
        if spec.get(host):
            problems.append(f"uses {host}")
    context = spec.get("securityContext") or {}
    if context.get("runAsNonRoot") is not True or context.get("runAsUser") in (None, 0):
        problems.append("may run as root")
    if (context.get("seccompProfile") or {}).get("type") != "RuntimeDefault":
        problems.append("runs without RuntimeDefault seccomp")
    for volume in spec.get("volumes") or []:
        empty = volume.get("emptyDir")
        if empty is None or set(volume) != {"name", "emptyDir"}:
            problems.append(f"mounts volume {volume.get('name')}, which is not a scratch folder")
        elif empty.get("medium") != "Memory" or not empty.get("sizeLimit"):
            problems.append(f"scratch folder {volume.get('name')} has no size in memory")
    if spec.get("initContainers"):
        problems.append("has init containers")
    return problems


def container_problems(container: dict) -> list[str]:
    """The rules of each container."""
    name = container.get("name")
    problems = []
    context = container.get("securityContext") or {}
    if context.get("readOnlyRootFilesystem") is not True:
        problems.append(f"{name}: root is writable")
    if context.get("allowPrivilegeEscalation") is not False:
        problems.append(f"{name}: may escalate")
    if context.get("privileged"):
        problems.append(f"{name}: is privileged")
    capabilities = context.get("capabilities") or {}
    if capabilities.get("drop") != ["ALL"] or capabilities.get("add"):
        problems.append(f"{name}: keeps capabilities")
    limits = (container.get("resources") or {}).get("limits") or {}
    for resource in ("memory", "cpu"):
        if not limits.get(resource):
            problems.append(f"{name}: no limit on {resource}")
    for port in container.get("ports") or []:
        if port.get("hostPort"):
            problems.append(f"{name}: publishes a host port")
    return problems


def selects(policy: dict, component: str) -> bool:
    labels = ((policy.get("spec") or {}).get("podSelector") or {}).get("matchLabels") or {}
    return labels.get("app.kubernetes.io/component") == component


def only_app_pods(peer: dict) -> bool:
    """A source of traffic that is the app's pods of this namespace, and nothing else."""
    if set(peer) != {"podSelector"}:
        return False
    selector = peer["podSelector"] or {}
    if (selector.get("matchLabels") or {}).get("app.kubernetes.io/name") != "kenwerk":
        return False
    for expression in selector.get("matchExpressions") or []:
        if (
            expression.get("key") == "app.kubernetes.io/component"
            and expression.get("operator") == "In"
            and set(expression.get("values") or []) <= APP_COMPONENTS
        ):
            return True
    return (selector.get("matchLabels") or {}).get("app.kubernetes.io/component") in APP_COMPONENTS


def policy_problems(policies: list[dict], component: str) -> list[str]:
    """The NetworkPolicy of one service: in from the app only, out to nobody."""
    mine = [p for p in policies if selects(p, component)]
    if not mine:
        return ["has no NetworkPolicy"]
    problems = []
    for policy in mine:
        spec = policy.get("spec") or {}
        if "Egress" not in (spec.get("policyTypes") or []) or spec.get("egress"):
            problems.append("may reach out")
        if "Ingress" not in (spec.get("policyTypes") or []):
            problems.append("takes in anyone")
        for rule in spec.get("ingress") or []:
            peers = rule.get("from") or []
            if not peers or not all(only_app_pods(peer) for peer in peers):
                problems.append("takes in others than the app")
            if not rule.get("ports"):
                problems.append("takes in every port")
    return problems


def check(documents: list[dict]) -> tuple[int, list[str]]:
    """Returns how many optional services there are, and every broken rule."""
    policies = [d for d in documents if d.get("kind") == "NetworkPolicy"]
    found, problems = 0, []
    for document in documents:
        labels = (document.get("metadata") or {}).get("labels") or {}
        if document.get("kind") != "Deployment" or LABEL not in labels:
            continue
        found += 1
        name = document["metadata"]["name"]
        template = document["spec"]["template"]
        component = (template.get("metadata") or {}).get("labels", {}).get("app.kubernetes.io/component")
        spec = template["spec"]
        broken = pod_problems(spec) + policy_problems(policies, component)
        for container in spec.get("containers") or []:
            broken += container_problems(container)
        problems += [f"{name}: {problem}" for problem in broken]
    return found, problems


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--expect", type=int, default=0, help="the least number of optional services")
    args = parser.parse_args()
    documents = [d for d in yaml.safe_load_all(sys.stdin) if isinstance(d, dict)]
    found, problems = check(documents)
    if found < args.expect:
        problems.append(f"found {found} optional services, expected at least {args.expect}")
    for problem in problems:
        print(f"optional service {problem}", file=sys.stderr)
    if problems:
        return 1
    print(f"{found} optional services kept apart")
    return 0


if __name__ == "__main__":
    sys.exit(main())
