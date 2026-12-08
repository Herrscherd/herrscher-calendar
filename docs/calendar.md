# Calendar connector

## Settings

| Setting | Default | Meaning |
|---|---|---|
| `client_id` | none, required | OAuth client ID of the Google Cloud project. |
| `calendars` | `primary` | Calendars exposed to the operator, separated by commas. |
| `mail_instances` | empty | Mail instances whose messages may be linked to the meetings of this calendar, separated by commas. Empty means no mail is read. |
| `prep_minutes` | `30` | How many minutes before a meeting its preparation sheet is posted, between 1 and 720. |

`mail_instances` is checked when the calendar is registered: a name that is not a mail instance of the host is refused. A listed instance that is removed later is skipped at runtime, and the operator receives one notice per absent instance (`calendar.notice.mail_absent`) until the next search that no longer finds it absent.

## Meeting preparation

Every minute the connector looks at the meetings starting within `prep_minutes`. For each timed meeting with a title, it posts one preparation notice (`calendar.notice.meeting_prep`) with the title, the start and the number of linked mails.

A mail is linked to a meeting when all of these hold:

- it was sent in the 14 days before the meeting start, and not after it;
- its subject, once reply and forward prefixes are removed and case and spacing are ignored, equals the meeting title;
- every correspondent of the mail (sender and recipients) is an attendee of the meeting.

The search goes through the host broker, which only queries the instances listed in `mail_instances`. The calendar never names a mail instance itself. Results are returned at most 10 per meeting.

Each meeting is announced once: its identifier is kept in the connector's local ledger (`prep.json`, in the instance state directory) until the operator acknowledges the notice.

## Known limits

- Linking a meeting to a session by an explicit link is not implemented.
- Updating or removing a preparation notice when the meeting changes is not implemented; a moved meeting gets a new notice at its new start.
- The preparation check calls Google Calendar every minute for each calendar instance that has notify hooks, even when no meeting is due. Watch the Google Calendar quota before raising the number of instances.
