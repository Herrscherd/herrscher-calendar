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

Every minute the connector looks at the meetings starting within `prep_minutes`. For each timed meeting with a title, it posts one preparation notice (`calendar.notice.meeting_prep`) with the title, the start and the number of linked mails. When the operator has linked a session to the meeting (operation `link`, with the meeting identifier of the notice and the session name), the notice also lists the linked sessions.

Google Calendar is not queried every minute. The connector keeps the events of the window from now to `prep_minutes` plus 10 minutes, and refreshes it at most every 10 minutes. Preparation decisions are made from that cache, so a change in Google Calendar reaches the operator within 10 minutes.

When a meeting moves or is cancelled before its notice is acknowledged, the notice already posted is withdrawn (`withdraw` on the operator notice, the message is removed from the chat). A withdrawal that finds the message already gone counts as done. A moved meeting then gets a new notice at its new start if it is still inside the lead window. A withdrawal is kept until the operator acknowledges it, so it is never posted twice.

A mail is linked to a meeting when all of these hold:

- it was sent in the 14 days before the meeting start, and not after it;
- its subject, once reply and forward prefixes are removed and case and spacing are ignored, equals the meeting title;
- every correspondent of the mail (sender and recipients) is an attendee of the meeting.

The calendar asks the host, through its peer resolver, only for the instances listed in `mail_instances`. The host refuses any other name, and with no instance listed no search is made. Each instance answers with the metadata searcher of the `mailapi` package, and the answers are merged into at most 10 mails per meeting.

Each meeting is announced once: its identifier is kept in the connector's local ledger (`prep.json`, in the instance state directory) until the operator acknowledges the notice.

## Known limits

- The host does not yet carry the meeting identifier from a preparation notice to the session it opens. The `link` operation records the association, but nothing calls it automatically.
- The events of a meeting are read from the cache refreshed every 10 minutes, so a change in Google Calendar is reflected with that delay.
- Absence of a listed mail instance is detected from `contracts.ErrPeerAbsent`, which the host returns when the instance is no longer held; the calendar does not inspect the instance itself.
