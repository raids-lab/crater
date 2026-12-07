---
title: Model
description: Learn how to browse, download, register, share, and mount models in Crater
---

## What Is a Model

A model is a registered resource pointing to a location in shared storage, mounted read-only by default for convenient reuse and sharing. Crater can download models directly from ModelScope or HuggingFace, or register an existing directory in the file system as a model.

Creating a model in the Web UI marks it as **Read-only** (`editable: false`) by default; whether a job mount is read-only or read-write is governed by the resource's `editable` flag (shown as **Read-only** or **Editable** on its detail page, following the same rule as [Datasets](./dataset.md) and [Share Files](./sharefile.md)).

## Viewing and Managing Models

Under **Data Management - Models**, you can view models created by you, shared directly with you, or shared with your current account.

![model](./img/model.webp)

Each model shows its metadata and available actions. Open the model's **Files** tab to browse files and copy the logical shared-storage path that jobs can mount; cluster-specific physical directory prefixes are not shown. Historical downloads may still use a longer path containing the source and revision. Crater does not move those directories automatically because existing jobs may depend on them.

- **Cancel share**: Removing a user or account under the **User Shares** or **Account Shares** tab revokes access for that user or account only; the model record and underlying files remain intact.
- **Delete model record**: Deleting a model registration removes the record and its sharing links, **without deleting the underlying files in shared storage**. To delete actual files, use **Data Management - File System** (requires `RW` permission on that space).

## Download a Model from a Repository

Select **Download model**, then enter the source, repository ID (for example, `Qwen/Qwen3-32B`), revision, and an optional access token. New downloads use the canonical path:

```text
public/Models/<owner>/<repository>
```

Crater keeps one public resource for each repository ID. If a Ready, pending, downloading, or paused record already exists, Crater reuses that record and its actual path instead of downloading another copy for a different source, revision, or historical path format. Each requesting user is associated once, and the record's reference count is the number of associated users. If no valid record exists, retry the failed record or submit the same repository from another source where it exists.

The download Job detects upstream errors such as a missing repository, an invalid revision, or insufficient access and then moves the task to Failed. A new task or failed-task retry clears incomplete files from the canonical public directory before downloading, preventing content from different sources from being mixed. Resuming a paused task preserves its existing progress. Only a Ready record represents a complete, usable model. Deleting a download task record (admin-only) removes the task record and stops any active download Job, without deleting stored files. See [Model and Dataset Download Quotas](./download-quota.md) for quota rules.

## How to Create a Model

If the model files are already in storage, select **Create model**, enter the model name and description, choose the folder, and optionally add tags and the upstream repository address.

![model-create](./img/model-create.webp)

Model names must be unique. The folder picker displays visible directories across your public, personal, and current account spaces (built-in public collection roots such as `public`, `public/Models`, and `public/Datasets` are blocked by the path policy).

![alt text](./img/select-file.webp)

## How to Use a Model

On the new job page, add a mount in the **Data Mounts** panel on the right, select the model, and mount it into the container.

![alt text](./img/mount.webp)
