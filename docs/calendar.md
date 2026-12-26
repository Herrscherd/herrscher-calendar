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

Every minute the connector looks at the meetings starting within `prep_minutes`. For each timed meeting with a title, it posts one preparation notice (`calendar.notice.meeting_prep`) with the title, the start and the number of linked mails. The notice also lists the sessions linked to the meeting. The operator links a session to a meeting with the operation `link`, given the meeting identifier of the notice and the name of the session (letters, digits, dashes or underscores, 64 characters at most), as `herrscher calendar link <account> --meeting <meeting> --session <session>`. The account is the calendar instance and is given as a word; the meeting and the session are always flags. Mixing the two forms, as in `link <account> <meeting> <session>`, is refused. The operation `unlink` takes the same arguments and removes that link: `herrscher calendar unlink <account> --meeting <meeting> --session <session>`. Both are reserved to the operator: an agent cannot link or unlink a meeting, and a session name that is empty or malformed is refused. A moved meeting keeps its linked sessions, since the link is kept on the event and not on its start.

Google Calendar is not queried every minute. The connector keeps the events of the window from now to `prep_minutes` plus 10 minutes, and refreshes it at most every 10 minutes. Preparation decisions are made from that cache, so a change in Google Calendar reaches the operator within 10 minutes.

When a meeting already announced moves or is cancelled before it starts, its notice is withdrawn (`withdraw` on the operator notice, the message is removed from the chat). The withdrawal waits for the host to acknowledge the notice, since only then is the message known to be in the chat. When the host stops after it posted the notice and before it acknowledged it, a meeting cancelled meanwhile is withdrawn only if the host, once restarted, sends that acknowledgement again: a host that does not remember the notices it posted leaves the message in the chat. A withdrawal that finds the message already gone counts as done. A moved meeting then gets a new notice at its new start if it is still inside the lead window. A withdrawal is returned until the host acknowledges it, even past the start the meeting had, and even when the meeting comes back meanwhile: the meeting is then announced again after that acknowledgement.

A mail is linked to a meeting when all of these hold:

- it was sent in the 14 days before the meeting start, and before the meeting starts;
- its subject, once reply and forward prefixes are removed and case and spacing are ignored, equals the meeting title;
- every correspondent of the mail (sender and recipients) is an attendee of the meeting.

The calendar asks the host, through its peer resolver, only for the instances listed in `mail_instances`. The host refuses any other name, and with no instance listed no search is made. The search names the addresses of the attendees, so a meeting without attendees searches no mail, and neither does a meeting whose title holds only reply and forward prefixes. An attendee whose address is missing or malformed is left out of the search. A room is never searched, but a mail copied to a room of the meeting stays linked. Each instance answers with the metadata searcher of the `mailapi` module, the contract the mail connector publishes and the only part of it this repository imports, and the 10 most recent linked mails are kept for each meeting.

The number of linked mails can be lower than the real one: Google Calendar left guests out of its answer (`attendeesOmitted`), more than 50 people are invited, an instance answered with as many mails as it was asked for, or more than 10 mails are linked. The notice then says that the search was partial (`calendar.notice.meeting_prep_partial`, or `calendar.notice.meeting_prep_partial_sessions` when sessions are linked).

The notice of a meeting is returned until the host acknowledges it, and again only after a withdrawal of that meeting has been acknowledged. The connector's local ledger (`prep.json`, in the instance state directory) records a meeting before its notice is returned, then the acknowledgement of the host, and forgets the meeting when it starts. A withdrawal alone stays past the start, until it is acknowledged. A meeting that cannot be recorded, for instance before the first synchronization has created the directory, is announced all the same: the failure is reported to the host, the connector keeps the meeting in memory, and records it as soon as the ledger can be written. That memory does not survive a restart: a meeting cancelled before its notice was recorded is then not withdrawn. When the ledger cannot be read, or when an announced meeting has started or been cancelled and that change cannot be written, the failure is reported and no meeting notice is returned until the ledger works again. An acknowledgement repeated for an announcement or for a withdrawal already settled changes nothing, and neither does one for a meeting the connector never announced.

Reminders, withdrawals and meetings do not hold each other back. When a mail search fails, only the notice of its meeting waits for the next round; the failure is reported to the host with the other notices. When Google Calendar cannot be read, the reminders are still announced.

An attendee of an event that cannot be read is ignored: the event and its invitation remain available, and the account can still answer when its own entry is readable. When no readable entry is the one of the account and at least one entry is unreadable, `respond` reports an unreadable event, since that entry may be the one of the account. The operation `invite` still refuses an event with an unreadable attendee, because it writes the whole list back.

## Known limits

- The mail search names at most the first 50 people invited to a meeting, so a mail exchanged only between later guests is not found. The notice says that the search was partial.
- One search reads at most 50 mails per listed instance. A meeting whose notice is acknowledged is not searched again; until then, each round searches again, for instance after a failed search or a failed delivery.
- The events of a meeting are read from the cache refreshed every 10 minutes, so a change in Google Calendar is reflected with that delay.
- Absence of a listed mail instance is detected from `contracts.ErrPeerAbsent`, which the host returns when the instance is no longer held; the calendar does not inspect the instance itself.
