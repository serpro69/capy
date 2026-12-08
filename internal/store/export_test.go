package store

// SectionPageSQL returns the fixed statements GetSectionPage runs against one
// table, so the external workload test explains the queries production uses.
func SectionPageSQL(table SectionTable) (member, identities, section string, err error) {
	queries, err := sectionQueriesFor(table)
	return queries.member, queries.identities, queries.section, err
}
