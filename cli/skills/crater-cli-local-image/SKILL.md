---
name: crater-cli-local-image
version: 1.0.0
description: "Build or adapt a Dockerfile for a Crater job, or publish an existing local Docker image to a Crater Harbor project and register it in the image list. Use when a user supplies image requirements, a Dockerfile, a base image, or a built image for this local Docker workflow."
---

# Build and push Crater images

Use the user's language. Take the Harbor registry, project and username from the request or the copied Crater instruction. Complete the stages the user requests.

## Start with the user's input

- **Existing built image** — If asked to publish it, use `docker image inspect` to check its platform and `docker tag` for the destination. Use the published platforms for registration.
- **Dockerfile or named base image** — Read the Dockerfile, its `FROM` instructions and build arguments, and the project's dependency files. Use the supplied base, versions and build context. If a requested platform or dependency conflicts with the base, explain the concrete conflict and confirm a change before replacing it.
- **Requirements without a base** — Reuse a suitable image specified in the project, or choose one that fits the workload. Read [Base image selection](references/base-images.md) when you need to recommend an accelerator image or confirm a platform.

Apply constraints already given or evident in the project. Ask only about an unresolved fact that changes the current build, check or import. For example, ask about the target platform if it changes which base is usable, or the job type if it changes the tools to include. If the user pasted only the Crater instruction, ask them to share their requirements, Dockerfile or existing image.

## Build and check

- Use local Docker. Apply the user's platform selection and build for multiple platforms only when requested and supported by the base and dependencies.
- When adapting an image for Crater, include OpenSSH server and Zsh. Generate SSH host keys at runtime. For a requested JupyterLab or Web IDE entry, make `jupyter lab` or `code-server` available to the job user, include Bash, `sudo`, and user/group tools, and register the selected Python kernel for JupyterLab. Use an interactive job for terminal or IDE debugging. For a custom job, give the foreground command, working directory and mounts, for example `exec python -u train.py` with the project mounted at `/workspace`.
- After a build or adaptation, check the requested tools and one or two relevant imports in a short local container run. If a target accelerator job is already available, run one device query and a tiny computation as the job user. Report which checks ran.

## Push and import

1. Push a versioned tag to `<registry>/<project>/<repository>:<tag>`. Use the existing Docker login. If authentication is needed, ask the user to run `docker login <registry> --username <username>` and enter the password in their terminal. Direct them to **Image Creation → Get Initial Credentials** if they need to generate or reset it. If Harbor reports a quota error, read [Free Harbor project space](references/harbor-quota.md).
2. Check the pushed reference and digest with `docker buildx imagetools inspect <full-reference>`. For a single-platform manifest, use `--format '{{json .Image}}'` to read its OS and architecture.
3. For CLI use, apply [crater-cli-shared](../crater-cli-shared/SKILL.md) and confirm the active identity targets the same Harbor project. Use `crater auth ls --json` and `crater image harbor ls --repository <repository> --json --no-interactive`, which returns `registry` and `project`. With older CLI or server versions, check the same values with `crater image harbor info` and `crater image quota get`. If needed, ask the user to select or sign in to the matching Crater account.
4. Register with `crater image harbor import <repository> <tag> --type <job-type> --json --no-interactive`. Use `jupyter`, `webide` or `custom` for the respective job. Pass `--archs <verified-platforms>` when Harbor lacks platform data. Report an existing registration when the version is already imported. If the version-aware command is unavailable, check for the full image link in the image list before using `crater image upload --image <full-reference> --type <job-type> --archs <verified-platforms>`. Verify the record with `crater image ls`.
5. If the user wants the CLI and it is missing, offer `npm install --global @raids-lab/crater-cli`. For the web route, use **Image Creation → Registry Images → version menu → Import to image list**. Report the final reference, verified platforms and import status.
