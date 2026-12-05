# herrscher-calendar

**The calendar connector of herrscher, on Google Calendar.** It gives the
`calendar` family of herrscher its kinds and its read operations, and owns
everything the Google Calendar API needs. herrscher does the rest: the verbs,
the self tools, the access of each agent, the journal, the quotas and the
local files.

Category: connector. Port: `contracts.Connector`. Family: `calendar`.

This repository is being built. Its first commit only sets up the module, the
license, the quality chain and the continuous integration.

## Development

`scripts/check.sh` is the local quality gate. It needs Go 1.27 and runs the
same checks as the continuous integration.
