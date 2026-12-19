package plugin

import "strings"

// foldE folds a text for a search by a part of it: case by the ICU collation
// nabu_ci and «ё» as «е». The stand database has the locale C, where lower()
// and ILIKE fold only ASCII letters.
func foldE(expr string) string {
	return "replace(lower(" + expr + " COLLATE nabu_ci), 'ё', 'е')"
}

// personKey is the normalized name_key of a person, matching the generated
// column of comm_people.
func personKey(name string) string {
	return strings.ReplaceAll(strings.ToLower(normalizeName(name)), "ё", "е")
}
