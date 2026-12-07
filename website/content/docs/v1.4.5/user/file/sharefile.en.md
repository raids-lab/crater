---
title: Share Files
description: Learn how to create, share, browse, and mount shared files, including read/write and deletion rules
icon: HomeIcon
---

# Share Files

## What Are Share Files

A Share File is a registered resource pointing to a path in shared storage so you can share files or directories with specific users or accounts and mount them in jobs.

## Differences from Datasets/Models and Read/Write Rules

Datasets, models, and shared files use the same registration and mount mechanism, differing in their default editability and typical usage:

- **Default setting**: Creating a **Share File** in the Web UI marks it as **Editable** (`editable: true`) by default, whereas creating a **Dataset** or **Model** marks it as **Read-only** (`editable: false`) by default.
- **Mount access depends on the resource flag, not the type alone**: Whether a mounted resource is writable in a job depends on its `editable` flag (shown as **Editable** or **Read-only** under the resource title in its detail page), rather than being unconditionally writable just because it is a Share File. Via the API, a Share File can be created as read-only (`editable: false`), and a dataset or model can be created as editable.
- **Web browsing vs. writes**: In the **Files** tab on a Share File's detail page, authorized users can browse files and copy the logical mount path; direct upload or deletion is not performed in the detail view. To modify files, mount an **Editable** Share File in a job, or edit the underlying path in [File System](./file.md) if you have `RW` permission on that space.

## Viewing and Managing Share Files

Under **Data Management - Share Files**, you can view shared files created by you, shared directly with you, or shared with your current account.

![sharefile](./img/sharefile.webp)

On the detail page, the creator and platform administrators see four actions in the top-right corner: **Edit** (update name, description, path, etc.), **User Share**, **Account Share**, and **Delete**.

![image-sharefiledetail](./img/sharefiledetail.webp)

### Cancel Share vs. Delete Record vs. Delete Data

- **Cancel share**: Removing a user or account under the **User Shares** or **Account Shares** tab revokes access for that user or account only; both the Share File record and the underlying storage files remain intact.
- **Delete record**: Using the delete button on the detail page removes the Share File registration and all sharing links, **without deleting the underlying files in shared storage**.
- **Delete actual data**: To delete the underlying files or folders from storage, go to **Data Management - File System** (requires `RW` permission on that space).

## Creating a Share File

Select **Create Share File** in the top-left corner of the Share Files page, enter a name and description, and select the target file or folder.

![image-sharefilecreate](./img/sharefilecreate.webp)

The path picker displays visible directories across your public, personal, and current account spaces (it is not limited to writable paths; built-in public collection roots such as `public`, `public/Models`, and `public/Datasets` are blocked by the path policy). Share Files created in the Web UI are not public to all users by default; grant access after creation via **User Share** or **Account Share**.

## Mounting Share Files

On the new job page, add a mount in the **Data Mounts** panel on the right, switch to the dataset/shared-resource tab, search for the Share File, and mount it into the container.

![alt text](./img/mount.webp)
