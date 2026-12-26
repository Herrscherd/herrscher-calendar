# herrscher-calendar

**The calendar connector of herrscher, on Google Calendar.** It gives the
`calendar` family of herrscher its kinds and its read operations, and owns
everything the Google Calendar API needs. herrscher does the rest: the verbs,
the self tools, the access of each agent, the journal, the quotas and the
local files.

Category: connector. Port: `contracts.Connector`. Family: `calendar`.

## Operations

- `calendars` lists the calendars of an account and says which ones the
  instance exposes.
- `events` lists the events of the exposed calendars in a window of 31 days at
  most, in the zone asked for, followed by the scheduled runs the host keeps in
  that window. A scheduled run has the origin `schedule`, a start and no end,
  and the events of Google Calendar have the origin `calendar`. When the host
  lists fewer scheduled runs than the window holds, the answer says so.
- `free` lists the free windows of at least the minutes asked for, in the same
  window. The scheduled runs of the host take one minute each in the busy
  times. When the host lists too many of them to tell which times are free, the
  call is refused with `ErrOccupationsCapped` instead of giving a free window
  that may be taken. An event the account declined takes no time here, nor in
  `create`, `book` and the conflicts of `invitation`; `events` still lists it.
- `create` writes an event in one exposed calendar. It is an effect write and
  proposable: an agent may propose a call, and the operator keeps or ignores
  it. The event never has invitees: the call sends no invitation, and the
  request asks Google Calendar to send none. An event of the calendar already
  there with the same title and start is kept without a write, and the answer
  says so. A time that another event of the calendar takes, in the events read
  just before the write, is refused with `ErrEventConflict`. No guard stops a
  concurrent write: two creations on the same time can both pass.
- `invite` adds invitees to an event of an exposed calendar and makes Google
  Calendar send them their invitations. It is an effect admin: only the
  operator runs it, never a session. Each address is checked before any call,
  and no call is made when every address is already on the event. An event
  that Google Calendar sends without its version is refused before any write.
  Otherwise the whole list of attendees is written back with the request asking
  Google Calendar to send invitations, so Google may also send an update to the
  people already on the event: the connector cannot limit that send to the new
  ones.
- `book` reserves a slot in one exposed calendar with its invitees, in a single
  call that asks Google Calendar to send the invitations. It is an effect
  admin: only the operator runs it, never a session, and it is not proposable.
  The addresses, the exposure of the calendar and the free time are checked
  before any write, so a busy slot, an invalid address or a hidden calendar
  writes nothing. `create` and `book` share one rule for an event already there
  (see "The same event" below). When that event is the same event, `book` keeps
  it and adds only the invitees missing from it, without a second event. Any
  other event at that time is a conflict, and nothing is written. When the
  service does not confirm a write that may have landed (a cut connection, a
  5xx, or an unreadable answer after a success), the answer says the outcome is
  unknown and a new `book` on the same slot checks and keeps it. A refusal the
  service states (400, 403, 404, 412, 429 and the others under 500) keeps its own
  error and says nothing was kept. A read that fails before the write is a
  failure before anything left, so nothing was written. The answer is the event,
  its invitees and whether it was kept.
- `invitation` reads an invitation from the mail by its iCalendar UID, looked up
  in the exposed calendars. It is an effect read, so a session may run it. The
  answer gives the event (title, organizer, start, end, location, recurrence),
  the answer the account has given so far, and the busy events of the exposed
  calendars that overlap the event. The invitation itself, and every other copy
  of it that carries the same UID (in any exposed calendar), is never a conflict.
  When nothing overlaps, the answer says so. The location and the organizer are
  cleaned of control characters. A UID that no exposed event carries is a typed
  refusal (`ErrInvitationNotFound`).
  When one UID is carried by several events, one is chosen by fixed rules: a
  series master wins over its exceptions; a live copy wins over a cancelled one;
  across exposed calendars, the copy where the account is an invitee wins. If
  the rules cannot tell the events apart (several live events of one calendar,
  without a series master, and no other exposed calendar where the account is an
  invitee), the call is refused (`ErrUIDAmbiguous`). When every
  copy is cancelled, the answer shows the cancelled status and no conflict.
  For a recurring series, the answer gives the next occurrence and the instant up
  to which busy events are checked: 30 days after that occurrence. The conflicts
  are the busy events of the exposed calendars that overlap any occurrence in
  that window. A series with no occurrence left is shown as over, with no
  conflict (`series_over`).
- `respond` answers yes or no to an invitation by its UID, in the one exposed
  calendar the call names: `invitation` gives that calendar. It is an effect
  admin, reserved to the operator and not proposable, so no agent can reach it.
  It changes only the `responseStatus` of the account's own attendee entry. The
  write sends only that entry, with `attendeesOmitted` set to true, so Google
  Calendar keeps the other invitees as they are. The write carries the etag read
  just before as `If-Match` and asks Google Calendar to send the update to the
  organizer (`sendUpdates=all`). An etag that changed since the read is a refusal
  (`ErrEventChanged`): nothing is overwritten and the call is not replayed. When
  the event is a series master, the answer targets the master, never one of its
  exceptions. When the account already gave that answer, nothing is written and
  the answer says so. A cancelled event, an event the account organizes, an
  event that is already over, and an event that does not list the account as an
  invitee are typed refusals (`ErrEventCancelled`, `ErrOrganizerSelf`,
  `ErrEventPast`, `ErrNotParticipant`). A list of invitees that the service
  truncates and that does not show the account is refused
  (`ErrAttendeesIncomplete`). A recurring series is answered as a whole, and is
  refused as over (`ErrEventPast`) when no occurrence is left to come. An all-day
  event or occurrence is over only once its day has ended everywhere. A single
  occurrence is answered alone. The write follows the shared unknown-outcome rule
  below: a relaunch after an unknown outcome finds the answer already given and
  writes nothing.

### The same event

An event of the calendar is "the same event" as a booking for a slot when all
of these hold: its title equals the requested title once cleaned; its start and
its end equal the requested start and end; it is not an all-day event; its
status is `confirmed`; it is not transparent (marked "free"); it is not an
occurrence of a recurring series; and the operator is its organizer. Any event
that misses one of these conditions is not the booking: it goes through the
ordinary availability check, so an event that overlaps the slot is a conflict,
and a cancelled, declined, transparent or non-overlapping one does not block it.

### Unknown outcome

`create`, `invite`, `book` and `respond` share one rule. An outcome is unknown
only when the write itself (the `POST` that creates the event or the `PATCH`
that adds invitees or records an answer) may have left the machine and the answer was lost or unusable: a
transport error, a 5xx, or an answer that cannot be read or is too large after
a 2xx. A 4xx is a certain refusal, and nothing was kept. An access token that is
missing, a body that cannot be built, a read that fails before the write, or a
connection that was never opened is a failure before anything left the machine,
and the operation says so to the host. Running the same command again after an
unknown outcome keeps what is already there and never doubles it.

### Where the operator's access rule lives

The declarations of `book` and `respond` (effect admin, admin level, not
proposable) are proven by this connector's tests against the contract. The rule
that keeps an agent from reaching them lives in the host, not in this
repository: the tests here show the declarations only.

- `remind` keeps a reminder in one exposed calendar of an account, at an RFC
  3339 time. It is an effect write and proposable, like `create`: an agent may
  propose it, and the operator keeps or ignores it. A reminder sends nothing to
  Google Calendar and has no invitees.
- `reminders` lists the reminders of an account, each with its identifier and
  whether the operator has been told of it yet.
- `unremind` removes the reminder of an identifier. It is an effect admin: only
  the operator runs it.

The reminders of an account are kept in its instance directory, in a file of
mode 0600, and never leave the machine. `events` lists the reminders of the
window beside the events of Google Calendar and the scheduled runs, with the
origin `reminder`. Once a reminder is due, the connector's `Notify` hook hands
it to the host with the reminder's identifier. The reminder is marked as
announced only when the host acknowledges that it posted the notice through the
`Acknowledge` hook: until then the hook returns it again at each round, so a
reminder that could not be delivered, even across a restart of the daemon, is
sent once delivery becomes possible. When the host acknowledges a notice whose
delivery succeeded but whose acknowledgement was lost, the operator may receive
the reminder twice.

The host posts a notice to the first session that reaches the operator. When no
session reaches the operator, the notice waits for the next round.

A reminder takes a one-minute block in `free`, as a scheduled occupation does:
the free slots stop before its moment and resume one minute after it. This
block is a deliberate choice, kept so that a reminder and the slot it marks are
never offered together.

The host gives `events` and `free` their scheduled runs through the
`Occupations` window of their declaration (`from` and `to`), so this connector
never reads the host's schedule itself.

Both `events` and `free` read Google Calendar live on every call. Only when
Google Calendar cannot be reached do they fall back to the local copy kept by
the periodic sync, and only when that copy is complete, no older than two sync
intervals (30 minutes), and covers the whole window. Such an answer starts with
a notice giving the time of the sync, and its metadata carries the same
`source` and `synced_at` values. An answer that is not live is never presented
as current.

## Access

The OAuth flow asks for two scopes, `calendar.calendarlist.readonly`, which only
lists the calendars, and `calendar.events`, which reads the events and writes
them. The full `calendar` scope is never asked. The access token travels only
in the `Authorization` header. Redirects are refused and each answer is read up to
4 MiB. Titles, locations and
organizers are cleaned of control characters and line separators, and capped at
200 characters.
The OAuth client ID is a required setting of the instance, never a value built
into the connector.

## Pagination

Each listing follows its pages up to 20. A listing that the service still
continues after the twentieth page fails with `ErrTooManyPages` instead of
returning a partial answer, so no caller ever presents truncated events or free
windows as complete.

## Local copy

The host runs the sync for each connected instance once at start and then every
15 minutes, while the daemon runs. The sync reads the next 31 days of each
exposed calendar and writes a `snapshot.json` in the instance directory: events
kept as Google sent them, the all day events as civil dates. Each read converts them in the zone of the
request, so a snapshot answer and a live answer for the same window are the same.
The copy keeps at most 500 events; a longer window is stored incomplete and is
never used. The sync writes atomically, with mode 0600 in a 0700 directory.
Windows does not keep these modes: there the directory has the access rights of
the one that holds it.

`Forget` removes the instance directory and advances a generation counter kept
next to it. The host does not forget an instance while its sync runs, and does
not start a sync of an instance it no longer lists, so nothing is written after
the forget. A sync that was in flight when the connector forgot the instance
notices the new generation under the lock and writes nothing. `Holds` only reads
whether the directory exists.

## Peer hook and calendarapi

The connector offers its free slots to its peers through the `Peer` hook of
`contracts.ConnectorHooks`: the host gives a peer the instance its operator
declared, and only that one. The types a peer needs (`FreeSlotQuery`,
`FreeSlots`, `Period` and `FreeSlotFinder`) live in `calendarapi`, a Go module
of its own, versioned by its `calendarapi/vX.Y.Z` tags and without any
dependency: a peer imports it without pulling the connector.

A search follows the rules of `free`, reminders and local copy included. The
host gives its scheduled runs to the operation that asks, not to a peer, so the
caller passes them in `Busy`. The answer holds periods only, never a title, a
participant or a calendar name.

`free` refuses to answer when one exposed calendar cannot be read. A peer gets
the slots of the other calendars instead, with `Partial` set to true: a slot may
then be taken in the calendar that is missing. When no calendar can be read, or
when the failure concerns the whole account (access refused, quota spent,
service unreachable without a usable local copy), the search fails. The peer
learns only whether the operator has to restore the access
(`ErrFreeSlotAccess`) or whether the same search may succeed later
(`ErrFreeSlotUnavailable`), never a path or a calendar name. An answer taken
from the local copy carries the time of that copy in `SyncedAt`.

A search reads every exposed calendar again, like `free`: it costs one call per
calendar and per page of events, on the quota of the account.

A search never calls a peer in turn, so a calendar and a mail connector may
declare each other.

## Desktop interface

The plugin declares a read-only interface in `ui/ui.json`, embedded in the
binary: a rail with the calendars and the reminders. The accounts and the
reminders refresh every 5 minutes, since they are read locally. The calendars of
an account refresh every hour, since each refresh calls the calendar list of
Google and the calendars rarely change. The interface has no write action, and
its texts live in `locales/en.json` and `locales/fr.json`.

## Development

`scripts/check.sh` is the local quality gate. It needs Go 1.27 and runs the
same checks as the continuous integration.
