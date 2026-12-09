---
title: Job Template
description: Provides a way to quickly reproduce job creation
---

## What is a Job Template

A job template is a way for users to share the startup process of their jobs with others. For example, if you need to repeatedly submit similar batch jobs or want to share your batch job startup method with others, you can use this method. At the same time, users can also quickly reproduce some functions through job templates shared by other users.

## Creating a Job Template

In the top right corner when creating a job, there is a "Share Configuration" button. This button allows you to create a job template and share it.

![image-20250528111753509](./assets/jobtempalte.webp)

When creating, you can write a markdown document to add more detailed usage instructions for the job template. The usage instructions will appear in the lower left of the job template.
![image-20250528111900417](./assets/jobtemplateintroduction.webp)

![image-20250528112137032](./assets/jobtemplateintroshow.webp)

## Updating and Deleting a Job Template

A job template can only be updated or deleted by its creator. The creator can select their own job templates through a filter box to update or delete them.

![image-20250528114420132](./assets/jobtemplateselect.webp)

### Updating a Job Template

In the job template interface, click on the template you want to update to go to the job template details page. You can update the job template by updating the configuration.
![image-20250528114751221](./assets/jobtemplateupdate.webp)

### Deleting a Job Template

On the job template page, you can select delete by clicking on the identifier in the top right corner of the job template you want to delete.

![image-20250528115052427](./assets/jobtemplateoperator.webp)

![image-20250528115231577](./assets/jobtemplatedelete.webp)

## Configuration Import/Export and Reproducibility

- **Envelope and migrations**: Exported/imported JSON uses the `{version, type, data}` envelope, where `version` is the **form format version** (for example, `20261103` for current standard job forms), not the Crater software or documentation release version. On import, the form validates `type` and runs the migration chain across known older formats (handling node selection, removed `scheduleType`, `tensorboardLogDir`, and `sysAdminEnabled` reset). If `type` mismatches or no migration path exists, import fails—use the matching job form or recreate and re-export from the current form instead of manually editing `version`.
- **Review after import**: Import populates the form and resets `sysAdminEnabled` to `false` so imported templates do not retain privileged mode. Before submitting, review the active account (scheduling queue), image, resources, node restrictions, mounts (such as logical root `subPath: "user"`), `tensorboardLogDir`, and environment variables (see the [Job Configuration Reference](./job-configuration.md)).
- **Scope and reproducibility**: A template stores form configuration, including entered environment values; remove sensitive values before sharing. Image contents and dataset files are provided separately. For reproducible runs, also record the source code revision, image digest, dataset version, resource request, and output path, and maintain access permissions to the referenced resources.
