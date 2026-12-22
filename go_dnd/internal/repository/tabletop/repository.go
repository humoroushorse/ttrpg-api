package tabletop

// Conn is the connection or transaction the queries run on, for writes another package's queries make in the same
// transaction (the campaign log's).
func (q *Queries) Conn() DBTX { return q.db }
