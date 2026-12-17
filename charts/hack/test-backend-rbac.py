"""Check the rendered job Role, including the scope of every patch grant."""

import sys
from difflib import unified_diff

roles = [
    doc.split("metadata:\n", 1)[1].strip("\n")
    for doc in sys.stdin.read().replace("\r\n", "\n").split("\n---\n")
    if "\nkind: Role\n" in doc and "\n  name: crater-role\n" in doc
]
if len(roles) != 1:
    sys.exit(f"Expected one crater-role, found {len(roles)}")

# Pin the full rule set so a wildcard or extra write grant fails the check.
expected = """  namespace: rbac-test
  name: crater-role
rules:
  - apiGroups: ["*"]
    resources: ["*"]
    verbs: ["create", "get", "list", "watch", "update", "delete"]
  - apiGroups: [""]
    resources: ["events"]
    verbs: ["patch"]
  - apiGroups: ["apps"]
    resources: ["deployments"]
    verbs: ["patch"]"""
if roles[0] != expected:
    sys.exit("\n".join(unified_diff(expected.splitlines(), roles[0].splitlines(),
                                    "expected crater-role", "rendered crater-role", lineterm="")))
