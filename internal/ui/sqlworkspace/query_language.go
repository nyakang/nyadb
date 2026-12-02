package sqlworkspace

import (
	"errors"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/locales"
)

func queryLanguageMismatch() error {
	return errors.New(locales.Text("查询语言与原文档不一致；请恢复原连接模式，或新建查询文档。"))
}

func (d *Document) validateQueryLanguage(lease Lease) error {
	actual := ""
	if p, ok := lease.(contract.QueryLanguageLease); ok {
		actual = p.QueryLanguage()
	}
	expected := d.queryLanguage
	if expected == "" && actual != "" {
		expected = d.commandDialect
	}
	if actual != expected {
		return queryLanguageMismatch()
	}
	return nil
}

// Saved native documents retain their parser independently of later changes to
// the profile. Older ordinary SQL records with no language keep their format.
func (s *State) restoreQueryLanguage(d *Document, language string) {
	if language != "" {
		s.applyDocumentDialect(d, language)
		d.queryLanguage = language
	}
}
