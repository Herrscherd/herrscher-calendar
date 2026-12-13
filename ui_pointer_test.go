package calendar

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const accountsSample = `[{"name":"bravo","kind":"linked","folders":["Projets"],"default":"read","agents":{"agent-a":"write"}},{"name":"alpha","kind":"google-calendar","default":"none"}]`

var (
	errPointerUnresolved = errors.New("ui pointer resolves in no value the verb emits")
	errNoSample          = errors.New("ui binding has no emitted value to check its pointers against")
)

func rowsOf(t *testing.T, data any) []any {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	var rows []any
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

func emittedValues(t *testing.T) map[string]any {
	t.Helper()
	account := serve(t, func(writer http.ResponseWriter, _ *http.Request) {
		reply(t, writer, `{"items":[{"id":"work@example.test","summary":"Work","primary":true}]}`)
	})
	account.state = t.TempDir()

	calendars, err := listCalendars(t.Context(), account, contracts.OperationCall{})
	if err != nil {
		t.Fatal(err)
	}
	calendarPath, err := contracts.ParseScopedPath(primaryCalendar)
	if err != nil {
		t.Fatal(err)
	}
	ledger := &reminderLedger{}
	remembered := contracts.OperationCall{
		Paths:  map[string]contracts.ScopedPath{paramCalendar: calendarPath},
		Values: map[string]string{paramTitle: "Standup", paramAt: "2027-01-05T09:00:00Z"},
	}
	if _, rememberErr := ledger.remember(t.Context(), account, remembered); rememberErr != nil {
		t.Fatal(rememberErr)
	}
	reminders, err := ledger.listed(t.Context(), account, contracts.OperationCall{})
	if err != nil {
		t.Fatal(err)
	}

	var accounts []any
	if err := json.Unmarshal([]byte(accountsSample), &accounts); err != nil {
		t.Fatal(err)
	}
	return map[string]any{
		"calendar list":      accounts,
		"calendar calendars": rowsOf(t, calendars.Data),
		"calendar reminders": rowsOf(t, reminders.Data),
	}
}

func resolvePointer(value any, pointer string) error {
	unescape := strings.NewReplacer("~1", "/", "~0", "~")
	for _, segment := range strings.Split(pointer[1:], "/") {
		key := unescape.Replace(segment)
		switch node := value.(type) {
		case map[string]any:
			next, found := node[key]
			if !found {
				return fmt.Errorf("%q: %w", pointer, errPointerUnresolved)
			}
			value = next
		case []any:
			index, isIndex := arrayIndex(key, len(node))
			if !isIndex {
				return fmt.Errorf("%q: %w", pointer, errPointerUnresolved)
			}
			value = node[index]
		default:
			return fmt.Errorf("%q: %w", pointer, errPointerUnresolved)
		}
	}
	return nil
}

func arrayIndex(segment string, length int) (int, bool) {
	if segment != "0" && (segment == "" || segment[0] == '0' || strings.Trim(segment, "0123456789") != "") {
		return 0, false
	}
	index, err := strconv.Atoi(segment)
	return index, err == nil && index < length
}

func checkParam(ref string, row any) error {
	pointer, isRow := strings.CutPrefix(ref, "$row/")
	if !isRow {
		return nil
	}
	return resolvePointer(row, "/"+pointer)
}

func checkBlock(block *contracts.UIBlock, row any, emitted map[string]any) error {
	if block.Bind == nil {
		return checkScope(block, row, emitted)
	}
	for name, ref := range block.Bind.Params {
		if err := checkParam(ref, row); err != nil {
			return fmt.Errorf("param %q: %w", name, err)
		}
	}
	verb := strings.Join(block.Bind.Verb, " ")
	rows, isRows := emitted[verb].([]any)
	if !isRows || len(rows) == 0 {
		return fmt.Errorf("%q: %w", verb, errNoSample)
	}
	for _, item := range rows {
		if err := checkScope(block, item, emitted); err != nil {
			return err
		}
	}
	return nil
}

func checkScope(block *contracts.UIBlock, row any, emitted map[string]any) error {
	for _, field := range block.Fields {
		if err := resolvePointer(row, field.Path); err != nil {
			return fmt.Errorf("field %q: %w", field.Path, err)
		}
	}
	for index := range block.Children {
		if err := checkBlock(&block.Children[index], row, emitted); err != nil {
			return err
		}
	}
	return nil
}

func checkPointers(bundle contracts.UIBundle, emitted map[string]any) error {
	for index := range bundle.Declaration.Views {
		view := &bundle.Declaration.Views[index]
		if err := checkBlock(&view.Root, nil, emitted); err != nil {
			return fmt.Errorf("view %s: %w", view.ID, err)
		}
	}
	return nil
}

func TestTheDeclaredPointersResolveInWhatTheVerbsEmit(t *testing.T) {
	bundle, err := loadInterface(pluginDeclaration())
	if err != nil {
		t.Fatal(err)
	}
	if err := checkPointers(bundle, emittedValues(t)); err != nil {
		t.Fatal(err)
	}
}

func fieldsOf(block *contracts.UIBlock, fields []*contracts.UIField) []*contracts.UIField {
	for index := range block.Fields {
		fields = append(fields, &block.Fields[index])
	}
	for index := range block.Children {
		fields = fieldsOf(&block.Children[index], fields)
	}
	return fields
}

func declarationFields(declaration *contracts.UIDeclaration) []*contracts.UIField {
	var fields []*contracts.UIField
	for index := range declaration.Views {
		fields = fieldsOf(&declaration.Views[index].Root, fields)
	}
	return fields
}

func declarationBindings(declaration *contracts.UIDeclaration) []*contracts.UIBinding {
	var bindings []*contracts.UIBinding
	for index := range declaration.Views {
		bindings = append(bindings, allBindings(&declaration.Views[index].Root)...)
	}
	return bindings
}

func renameField(declaration *contracts.UIDeclaration, label, path string) int {
	changed := 0
	for _, field := range declarationFields(declaration) {
		if field.Label == label {
			field.Path = path
			changed++
		}
	}
	return changed
}

func TestTheDeclaredPointersRefuseAWrongKey(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*contracts.UIDeclaration) int
	}{
		{name: "calendar name read under another case", mutate: func(d *contracts.UIDeclaration) int {
			return renameField(d, "calendar.ui.field.calendar", "/Name")
		}},
		{name: "calendar identifier read under another key", mutate: func(d *contracts.UIDeclaration) int {
			return renameField(d, "calendar.ui.field.id", "/Id")
		}},
		{name: "account kind read under another key", mutate: func(d *contracts.UIDeclaration) int {
			return renameField(d, "calendar.ui.field.kind", "/Kind")
		}},
		{name: "reminder title read under another key", mutate: func(d *contracts.UIDeclaration) int {
			return renameField(d, "calendar.ui.field.title", "/summary")
		}},
		{name: "reminder moment read under another key", mutate: func(d *contracts.UIDeclaration) int {
			return renameField(d, "calendar.ui.field.at", "/due")
		}},
		{name: "account param reads the listing in the wrong case", mutate: func(d *contracts.UIDeclaration) int {
			changed := 0
			for _, binding := range declarationBindings(d) {
				if ref, bound := binding.Params["account"]; bound {
					binding.Params["account"] = strings.Replace(ref, "/name", "/Name", 1)
					changed++
				}
			}
			return changed
		}},
	}
	emitted := emittedValues(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bundle, err := loadInterface(pluginDeclaration())
			if err != nil {
				t.Fatal(err)
			}
			if tc.mutate(&bundle.Declaration) == 0 {
				t.Fatal("the mutation changed no pointer of the decoded declaration")
			}
			if err := checkPointers(bundle, emitted); !errors.Is(err, errPointerUnresolved) {
				t.Fatalf("got %v, want %v", err, errPointerUnresolved)
			}
		})
	}
}

func TestResolvePointerDescendsIntoArrays(t *testing.T) {
	var rows []any
	if err := json.Unmarshal([]byte(accountsSample), &rows); err != nil {
		t.Fatal(err)
	}
	if err := resolvePointer(rows[0], "/folders/0"); err != nil {
		t.Fatalf("/folders/0 does not resolve on the operator entry: %v", err)
	}
	for _, pointer := range []string{"/folders/1", "/folders/00", "/folders/-1", "/folders/x"} {
		if err := resolvePointer(rows[0], pointer); !errors.Is(err, errPointerUnresolved) {
			t.Fatalf("%s got %v, want %v", pointer, err, errPointerUnresolved)
		}
	}
	if err := resolvePointer(rows[1], "/folders/0"); !errors.Is(err, errPointerUnresolved) {
		t.Fatalf("/folders/0 on the minimal entry got %v, want %v", err, errPointerUnresolved)
	}
}
