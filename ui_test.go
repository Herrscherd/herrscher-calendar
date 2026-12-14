package calendar

import (
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/i18n"
	"github.com/Herrscherd/herrscher-contracts/i18n/i18ntest"
)

func declaredVerbs() []contracts.UIVerb {
	connector := Connector()
	family := connector.Family()
	verbs := []contracts.UIVerb{{Path: []string{family, "list"}, Owner: Kind, ReadOnly: true}}
	for _, spec := range connector.Operations() {
		verbs = append(verbs, contracts.UIVerb{Path: []string{family, spec.Name}, Owner: Kind, ReadOnly: spec.Effect == contracts.EffectRead})
	}
	return verbs
}

func loadInterface(plugin contracts.Plugin) (contracts.UIBundle, error) {
	bundle, err := contracts.LoadUI(&plugin)
	if err != nil {
		return contracts.UIBundle{}, err
	}
	if err := bundle.CheckVerbs(declaredVerbs()); err != nil {
		return contracts.UIBundle{}, err
	}
	return bundle, nil
}

func mutatedUI(t *testing.T, from, to string) fs.FS {
	t.Helper()
	files := fstest.MapFS{}
	err := fs.WalkDir(uiRoot{}, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(uiRoot{}, name)
		if err != nil {
			return err
		}
		if name == contracts.UIDeclarationFile {
			text := string(data)
			if !strings.Contains(text, from) {
				t.Fatalf("ui.json holds no %q to mutate", from)
			}
			data = []byte(strings.Replace(text, from, to, 1))
		}
		files[name] = &fstest.MapFile{Data: data}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func allBindings(block *contracts.UIBlock) []*contracts.UIBinding {
	var found []*contracts.UIBinding
	if block.Bind != nil {
		found = append(found, block.Bind)
	}
	for index := range block.Children {
		found = append(found, allBindings(&block.Children[index])...)
	}
	return found
}

func allTextKeys(declaration contracts.UIDeclaration) []string {
	var keys []string
	for _, entry := range declaration.Rail {
		keys = append(keys, entry.Label)
	}
	for index := range declaration.Views {
		keys = append(keys, declaration.Views[index].Title)
		keys = append(keys, blockTextKeys(&declaration.Views[index].Root)...)
	}
	return keys
}

func blockTextKeys(block *contracts.UIBlock) []string {
	var keys []string
	for _, text := range []string{block.Title, block.Empty} {
		if text != "" {
			keys = append(keys, text)
		}
	}
	for _, field := range block.Fields {
		keys = append(keys, field.Label)
	}
	for index := range block.Children {
		keys = append(keys, blockTextKeys(&block.Children[index])...)
	}
	return keys
}

func TestTheInterfaceLoadsAndItsVerbsAreDeclared(t *testing.T) {
	plugin := pluginDeclaration()
	if err := contracts.ValidateUI(&plugin); err != nil {
		t.Fatal(err)
	}
	if _, err := loadInterface(plugin); err != nil {
		t.Fatal(err)
	}
}

func TestEveryListRefreshesOnItsDeclaredPeriod(t *testing.T) {
	periods := map[string]int{
		"calendar list":      300,
		"calendar calendars": 3600,
		"calendar reminders": 300,
	}
	bundle, err := loadInterface(pluginDeclaration())
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for index := range bundle.Declaration.Views {
		for _, binding := range allBindings(&bundle.Declaration.Views[index].Root) {
			count++
			verb := strings.Join(binding.Verb, " ")
			want, declared := periods[verb]
			if !declared {
				t.Fatalf("%s has no declared period", verb)
			}
			if binding.Refresh.EverySeconds != want {
				t.Fatalf("%s refreshes every %d seconds, want %d", verb, binding.Refresh.EverySeconds, want)
			}
		}
	}
	if count != 4 {
		t.Fatalf("the views hold %d bindings, want 4: calendar list and calendar calendars, calendar list and calendar reminders", count)
	}
}

func TestEachRailEntryOpensItsView(t *testing.T) {
	want := map[string]string{
		"google-calendar.calendar": "google-calendar.calendars",
		"google-calendar.reminder": "google-calendar.reminders",
	}
	bundle, err := loadInterface(pluginDeclaration())
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle.Declaration.Rail) != len(want) {
		t.Fatalf("the rail holds %d entries, want %d", len(bundle.Declaration.Rail), len(want))
	}
	for _, entry := range bundle.Declaration.Rail {
		view, declared := want[entry.ID]
		if !declared {
			t.Fatalf("rail entry %s is not declared", entry.ID)
		}
		if entry.Opens != view {
			t.Fatalf("rail entry %s opens %s, want %s", entry.ID, entry.Opens, view)
		}
	}
}

func TestEveryTextOfTheInterfaceIsInBothLanguages(t *testing.T) {
	i18ntest.Check(t, localeRoot{})
	catalog, err := i18n.NewCatalog(nil, localeRoot{})
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := loadInterface(pluginDeclaration())
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range allTextKeys(bundle.Declaration) {
		if !catalog.Has(key) {
			t.Errorf("the catalog has no message %q", key)
		}
	}
}

func TestTheInterfaceRefusesABrokenDeclaration(t *testing.T) {
	cases := []struct {
		name string
		from string
		to   string
		want error
	}{
		{name: "unknown text key", from: `"calendar.ui.rail.reminders"`, to: `"calendar.ui.rail.missing"`, want: contracts.ErrUIText},
		{name: "view not declared", from: `"opens": "google-calendar.calendars"`, to: `"opens": "google-calendar.nope"`, want: contracts.ErrUIOpens},
		{name: "binding reads an undeclared verb", from: `"reminders"]`, to: `"nope"]`, want: contracts.ErrUIVerb},
		{name: "binding reads a writing verb", from: `"reminders"]`, to: `"remind"]`, want: contracts.ErrUIWrite},
		{name: "binding refreshes too often", from: `"everySeconds": 300`, to: `"everySeconds": 1`, want: contracts.ErrUIBinding},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plugin := pluginDeclaration()
			plugin.UI = mutatedUI(t, tc.from, tc.to)
			if _, err := loadInterface(plugin); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
