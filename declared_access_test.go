package calendar

import (
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

func TestEachOperationDeclaresTheConnectionAndLevelItReaches(t *testing.T) {
	want := map[string]contracts.Access{
		operationCalendars:  {Resource: contracts.ResourceConnection, Level: contracts.LevelRead},
		operationEvents:     {Resource: contracts.ResourceConnection, Level: contracts.LevelRead},
		operationFree:       {Resource: contracts.ResourceConnection, Level: contracts.LevelRead},
		operationReminders:  {Resource: contracts.ResourceConnection, Level: contracts.LevelRead},
		operationCreate:     {Resource: contracts.ResourceConnection, Level: contracts.LevelWrite},
		operationRemind:     {Resource: contracts.ResourceConnection, Level: contracts.LevelWrite},
		operationInvite:     {Resource: contracts.ResourceConnection, Level: contracts.LevelAdmin},
		operationBook:       {Resource: contracts.ResourceConnection, Level: contracts.LevelAdmin},
		operationUnremind:   {Resource: contracts.ResourceConnection, Level: contracts.LevelAdmin},
		operationLink:       {Resource: contracts.ResourceConnection, Level: contracts.LevelAdmin},
		operationUnlink:     {Resource: contracts.ResourceConnection, Level: contracts.LevelAdmin},
		operationInvitation: {Resource: contracts.ResourceConnection, Level: contracts.LevelRead},
		operationRespond:    {Resource: contracts.ResourceConnection, Level: contracts.LevelAdmin},
	}
	operations := Connector().Operations()
	if len(operations) != len(want) {
		t.Fatalf("the connector declares %d operations, want %d", len(operations), len(want))
	}
	for _, spec := range operations {
		if got := spec.Access(); got != want[spec.Name] {
			t.Errorf("operation %q declares %+v, want %+v", spec.Name, got, want[spec.Name])
		}
	}
}
