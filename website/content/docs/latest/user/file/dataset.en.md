---
title: Dataset
description: Learn how to browse, download, register, share, and mount datasets in Crater
icon: HomeIcon
---

# Dataset

## What Is a Dataset

A dataset is a registered resource pointing to a location in shared storage, mounted read-only by default for convenient reuse and sharing. Crater can download datasets directly from ModelScope or HuggingFace, or register an existing directory in the file system as a dataset.

## Differences Between Datasets/Models and Share Files

Datasets, models, and shared files all register shared-storage paths for job mounting:

- Creating a **Dataset** or **Model** in the Web UI marks it as **Read-only** (`editable: false`) by default, whereas creating a [Share File](./sharefile.md) marks it as **Editable** (`editable: true`) by default.
- Whether a job mount is read-only or read-write is governed by each resource's `editable` flag (shown as **Read-only** or **Editable** on its detail page), rather than its type name alone; API creation allows setting this flag explicitly.
- The Web detail page only supports browsing files and copying the logical path. To modify files directly in storage, you need `RW` permission on that space in [File System](./file.md).

## Viewing and Managing Datasets

Under **Data Management - Dataset**, you can view datasets created by you, shared directly with you, or shared with your current account.

![dataset](./img/dataset.webp)

Each dataset shows its metadata and available actions. Open the dataset's **Files** tab to browse files and copy the logical shared-storage path that jobs can mount; cluster-specific physical directory prefixes are not shown. Historical downloads may still use a longer path containing the source and revision. Crater does not move those directories automatically because existing jobs may depend on them.

- **Cancel share**: Removing a user or account under the **User Shares** or **Account Shares** tab revokes access for that user or account only; the dataset record and underlying files remain intact.
- **Delete dataset record**: Deleting a dataset registration removes the record and its sharing links, **without deleting the underlying files in shared storage**. To delete actual files, use **Data Management - File System** (requires `RW` permission on that space).

## Download a Dataset from a Repository

Select **Download dataset**, then enter the source, repository ID, revision, and an optional access token. New downloads use the canonical path:

```text
public/Datasets/<owner>/<repository>
```

Crater keeps one public resource for each repository ID. It reuses any existing Ready, pending, downloading, or paused record and its actual path, and associates each requesting user once. The reference count is the number of associated users. If no valid record exists, retry the failed record or submit the same repository from another source where it exists.

The download Job detects upstream errors such as a missing repository, an invalid revision, or insufficient access and then moves the task to Failed. A new task or failed-task retry clears incomplete files from the canonical public directory before downloading, preventing content from different sources from being mixed. Resuming a paused task preserves its existing progress. Only a Ready record represents a complete, usable dataset. Deleting a download task record (admin-only) removes the task record and stops any active download Job, without deleting stored files. See [Model and Dataset Download Quotas](./download-quota.md) for quota rules.

## How to Create a Dataset

Select **Create Dataset** in the top-left corner of the dataset page, enter a name and description, and select the target folder.

![dataset-create](./img/dataset-create.webp)

Dataset names must be unique. The folder picker displays visible directories across your public, personal, and current account spaces (built-in public collection roots such as `public`, `public/Models`, and `public/Datasets` are blocked by the path policy).

![alt text](./img/select-file.webp)

## How to Use a Dataset

On the new job page, add a mount in the **Data Mounts** panel on the right, select the dataset, and mount it into the container.

![alt text](./img/mount.webp)
