package calendar

import (
	"slices"
	"time"
)

func (p *prepper) recordAnnouncements(state string, now time.Time, keys []string) error {
	p.expectRecorded(state, now, keys)
	return p.updateWithUnrecorded(state, func(*prepLedgerDocument) bool { return false })
}

func (p *prepper) expectRecorded(state string, now time.Time, keys []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	announced := slices.DeleteFunc(slices.Concat(p.unrecorded[state], keys), func(key string) bool { return !startsAfter(key, now) })
	if len(announced) == 0 {
		delete(p.unrecorded, state)
		return
	}
	if p.unrecorded == nil {
		p.unrecorded = make(map[string][]string)
	}
	p.unrecorded[state] = slices.Compact(slices.Sorted(slices.Values(announced)))
}

func (p *prepper) updateWithUnrecorded(state string, edit func(*prepLedgerDocument) bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	err := p.updateLocked(state, func(ledger *prepLedgerDocument) bool {
		announced := ledger.announce(p.unrecorded[state])
		return edit(ledger) || announced
	})
	if err == nil {
		delete(p.unrecorded, state)
	}
	return err
}

func (p *prepper) update(state string, edit func(*prepLedgerDocument) bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.updateLocked(state, edit)
}

func (p *prepper) updateLocked(state string, edit func(*prepLedgerDocument) bool) error {
	ledger, err := p.load(state)
	if err != nil {
		return err
	}
	if !edit(&ledger) {
		return nil
	}
	return p.save(state, ledger)
}

func (p *prepper) load(state string) (prepLedgerDocument, error) {
	return loadLedger[prepLedgerDocument](state, prepLedgerName)
}

func (p *prepper) save(state string, ledger prepLedgerDocument) error {
	return saveLedger(state, prepLedgerName, ledger)
}
