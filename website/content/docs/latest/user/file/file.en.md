---
title: File System
description: Understand personal, account, and public spaces in Crater, including browsing, uploads, job mounts, and storage quota rules
---

## Where to View Storage Spaces

Under **Data Management - File System**, you can access three storage spaces: **Public Space** (`public`), **Account Space** (`account`), and **User Space** (`user`).

![alt text](./img/filesystem.webp)

The Account Space is only visible and accessible after you join and switch to a non-default account.

## Space Permissions and Read/Write Rules

Permissions for each space differ across the **File System** UI, **regular jobs**, and **image-build jobs**:

| Space | Visibility | File System Operations (Upload / New Folder / Move / Delete) | Regular Job Mount | Image-Build Job Mount |
| --- | --- | --- | --- | --- |
| User Space (`user`) | Owner only | Read-write (`RW`) | Read-write (`RW`) | **Read-only (`RO`)** |
| Account Space (`account`) | Members of the selected account | By account access mode: `RW` allows writes; `RO`/`AO` allow browsing and single-file download only | `RW` is read-write; `RO` / `AO` are **read-only** | **Read-only (`RO`)** |
| Public Space (`public`) | All users | By public access mode: `RW` allows writes; `RO`/`AO` allow browsing and single-file download only | `RW` is read-write; `RO` / `AO` are **read-only** | **Read-only (`RO`)** |

- **Read-Only (`RO`) and Append-Only (`AO`)**: Both modes mount **read-only** in jobs. In the File System web UI, uploading, creating folders, moving, and deleting require `RW` permission.
- **Image-build jobs**: Regardless of whether you have `RW` permission on `user`, `account`, or `public` spaces, mounts in image-build jobs are always forced **read-only (`RO`)** to prevent accidental modifications during builds.
- **Deleting files vs. deleting records**: Deleting an item in **File System** permanently removes the actual files or directories from shared storage. In contrast, canceling a share or deleting a [Dataset](./dataset.md), [Model](./model.md), or [Share File](./sharefile.md) entry only removes the sharing link or registration record and keeps the underlying data intact.

To perform write operations in the Public Space or Account Space, contact an administrator to grant `RW` permission.

## How to Use the File System

Taking your User Space as an example, you can browse your files and directories once inside.

![alt text](./img/userspace.webp)

- **Download**: Only individual files can be downloaded directly. To download a folder, archive it first (for example inside a Jupyter job) and download the archive.
- **Upload and create folders**: Use the toolbar to go up one level, upload a file, or create a folder. Regular uploads accept one file at a time (compress multiple files before uploading), and the size limit is shown in the upload button tooltip.
- **Move and delete**: In spaces where you have `RW` permission, use the row actions to move or delete files and folders.

![alt text](./img/upload.webp)

### Upload Large Files

In your personal space, select **Large file request**, choose a local file and a destination folder, and enter the reason for the upload. The **Upload tasks** list shows approval status, upload status, and progress.

After approval, open the task and reselect the original file to start uploading. The **Logs** tab records queueing, pauses, resumptions, and verification results. If the upload stops, reopen the same task and select the original file to continue from the last position confirmed by the server.

### Mount Files in Jobs

On the new job page, add a mount in the **Data Mounts** section on the right, choose **File Directory**, and select a target path from your visible public, personal, or current account spaces to mount into the container.

![alt text](./img/file-mount.webp)

### Storage Quota Check on Job Submission

Job creation checks your **personal space** CephFS storage quota and current usage (including staged personal large-file uploads) only when both conditions hold:

1. CephFS storage quota checking is enabled on the cluster;
2. The job configures at least one storage mount.

- Jobs created when storage quota checking is disabled, or jobs with **no storage mounts**, skip this check.
- If no limit is configured (quota `<= 0` / unlimited), the check passes.
- If usage has reached or exceeded the quota, or if reading the quota or current usage fails (for example, when the storage quota provider is temporarily unavailable), job creation is blocked and prompts you to retry later or remove all storage mounts if shared storage is not required.

## Managing Files in Jupyter

When running a Jupyter job, your User Space is mounted by default at `/home/<username>` inside the container, where you can create, edit, and upload files directly.

![alt text](./img/jupyter.webp)

### Using scp to Copy Files

Open a Terminal in Jupyter to transfer files to or from a remote server with `scp`. First, generate an SSH key pair:

```bash
ssh-keygen -t ed25519
```

Copy the public key from `~/.ssh/id_ed25519.pub` into `~/.ssh/authorized_keys` on the remote server. If `scp` is not yet installed in the container, install the client:

```bash
sudo apt-get update
sudo apt-get install openssh-client
```

Basic `scp` usage:

```bash
scp [options] [source file] [target address]
```

For example, to upload a local `file.txt` to `/tmp` on a remote server:

```bash
scp file.txt user@remote-host:/tmp
```

Replace `user` with your remote username and `remote-host` with the remote server's hostname or IP address. You can use the reverse direction to download files from the remote server as well.
