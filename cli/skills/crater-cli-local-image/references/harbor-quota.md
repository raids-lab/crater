# Free Harbor project space

1. Read usage and the project limit with `crater image quota get --json --no-interactive` or the **Image Creation** storage card. New personal projects default to 40 GiB.
2. Use `crater image harbor ls --all-pages --json --no-interactive` or **Registry Images**. Suggest specific superseded or untagged versions and explain the reason for each. Check whether jobs, image-list registrations, retained multi-platform manifests or build files still reference them.
3. Get confirmation for the exact versions. Delete a confirmed version through its row menu or `crater image harbor delete <repository> <digest> --yes --json --no-interactive`. The image-list delete action only removes its registration.
4. Recheck project usage before retrying the push. Shared layers affect the space reclaimed. [Harbor quotas](https://goharbor.io/docs/latest/administration/configure-project-quotas/)
