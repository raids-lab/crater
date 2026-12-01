# Crater CLI Job Templates and Cloning

Use this workflow to create a job from an exported form template or clone an existing job with overrides.

**Prerequisite: read [crater-cli-shared](../../crater-cli-shared/SKILL.md).** Use the selected executable's `job create TYPE --help` to check available options. During local development, use the workspace binary as described by the shared skill.

## Choose the Source

| Source | Input | Use |
| --- | --- | --- |
| `--from-template FILE` | Raw `{version,type,data}` template exported by the web UI or CLI | Restore a saved configuration |
| `--from-job JOB` | Exact platform job name | Fetch its saved template and create a new job |
| `--file FILE` | Complete API creation request | Submit request fields directly; this is not a form template |

Choose exactly one source. `TYPE` must match the template's `type`: `custom`, `jupyter`, `webide`, `pytorch`, or `tensorflow`. These template sources cannot be combined with the existing `--template` option. `--set` requires `--from-template` or `--from-job`.

Cloning restores the source's saved form, not its current container state, files, or running processes. The source job is unchanged. The new job uses the current login identity and Account (scheduling queue), so verify these match the user's intent before creating it. Use the platform job name from `job ls`, rather than assuming a display name is accepted.

## Typical Commands

Export a reusable template without the global JSON output envelope:

```bash
crater job template SOURCE_JOB --no-interactive > template.json
```

Do not add `--json` to this export: its output envelope is not an importable template. Check the export's exit status before using the file. A web-exported configuration can be used directly too.

Create from a custom-job template, or clone the saved configuration directly:

```bash
crater job create custom --from-template template.json \
  --name retry --command 'bash retry.sh' --json --no-interactive
crater job create custom --from-job SOURCE_JOB \
  --name retry --command 'bash retry.sh' --json --no-interactive
```

Override a hostname blacklist or just the distributed workers:

```bash
crater job create custom --from-job SOURCE_JOB \
  --name retry --selector 'kubernetes.io/hostname=NotIn:node-a,node-b' \
  --json --no-interactive
crater job create pytorch --from-job SOURCE_DDP_JOB \
  --name retry --set worker.replicas=4 \
  --set 'worker.command="python train.py"' --json --no-interactive
```

## Apply Overrides

- Only explicitly supplied flags replace template values. Common overrides include `--name`, `--alert=false`, `--env`, `--volume`, `--dataset`, and `--forward`. Single-node types also accept image and resource flags; custom jobs accept command, shell, and working-directory flags. CPU pinning is supported only for custom and Jupyter jobs.
- `--set PATH=JSON` addresses fields inside `data`, with exact case-sensitive names. Apply ordinary flags first, then repeated `--set` expressions in order. Quote JSON strings, for example `--set 'task.command="python train.py"'`. Distributed jobs use `ps` / `worker` paths instead of `task`; their image/resource overrides use `--set`. Jupyter and WebIDE startup is platform-managed and does not accept command overrides.
- Objects and arrays are replaced as a whole, not merged. `--env` and `--forward` replace their lists; `--volume` and `--dataset` each replace mounts of their own type. Use `--set 'envs=[]'` to clear user-configured environment variables. Do not use `null` or array-index paths.
- Template CPU cores and memory in GiB must be non-negative integers; replicas must be positive. `--memory 8192Mi` is accepted as 8 GiB, while fractional GiB is rejected. Required values must remain present after whole-object replacement, including each vGPU model's `value`; explicit zero is valid.

## Node Restrictions and Saved Defaults

Template mode accepts one hostname selector through `--selector`: `In` means whitelist and `NotIn` means blacklist. Other label selectors require an exact `--file` request. Alternatively use `nodeSelector.mode="include"` or `"exclude"` and `nodeSelector.nodes` through `--set`.

`--selector` or a nonempty `--set nodeSelector.nodes=...` enables restrictions. A whole `nodeSelector` override also enables them when `enable` is omitted; an explicit `enable:false` in that object is preserved. Append `--set nodeSelector.enable=false` last to disable restrictions. Changing only the mode or clearing nodes does not toggle the switch; enabled restrictions require a nonempty list. An omitted mode defaults to `include`, but an explicit empty mode is invalid. Importing a template alone does not automatically enable restrictions.

The CLI migrates supported template versions and saves the edited form for subsequent export or cloning. Imported SYS_ADMIN is reset to disabled. Only explicitly request `--set sysAdminEnabled=true` when the user intends it; backend authorization still applies.

An empty or omitted `tensorboardLogDir` stays empty or omitted in the saved template, while the request receives a default for the current user (under the workspace for WebIDE). A configured directory must start with `/`. Clearing `envs` does not suppress the generated `TENSORBOARD_LOGDIR`. Do not turn these request-only defaults into explicit template settings when cloning.
