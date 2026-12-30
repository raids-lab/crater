# Notification Center

## For users

- The top banner shows active platform announcements only, as a compact one-line summary. Click it to read the full content.
- Use the controls to move between announcements. The menu can hide the current announcement or all current announcements. An edited announcement becomes visible again.
- The header bell shows the personal unread count. It opens recent notifications with All, Unread, Announcements, and Personal filters. **View all notifications** opens the full inbox.
- Opening a personal notification marks it read. The inbox also supports **Mark all read**. Platform announcements do not have a personal read state.
- Personal notifications are immutable after publishing. Administrators can withdraw them; records are retained. System notifications are read-only but can also be withdrawn by an administrator.

## For administrators

- The entry is under **More → Notices**, with separate **Platform announcements** and **Personal notifications** tabs.
- Platform announcements require a title and body; category and severity are optional. They appear to every user in the top banner and notification center.
- Personal notifications target exactly one user selected with the user picker. They appear only in that user's inbox, never in the banner.
- Category is free text entered by the administrator. It is display-only and is not translated or filterable.
- Platform announcements can be edited or withdrawn. Personal and system notifications cannot be edited and can only be withdrawn. Withdrawal is logical; records remain.
- Publish, edit, and withdraw actions write operation-log entries. Failed or rolled-back actions do not leave a success entry.

## System notifications

When an administrator confirms and stops a GPU-hogging job, the system sends one **Job stopped** personal notification to the job owner with the job name, GPU count, nodes, and reason. Repeated confirmation of the same analysis does not send another notification. The administrator may optionally publish a platform announcement at the same time; its content is confirmed by the administrator.

## Current limitations

- No group send, account-wide send, scheduled publishing, expiry cleanup, user-side deletion, or physical administrator deletion.
- No retention limit or automatic cleanup.
- Email notifications are unchanged and are not synced into the inbox.
- The notification list is not paginated yet.
