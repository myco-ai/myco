package sqlite

import "database/sql"

// migrateMachineConfirmation adds the owner each computer agreed to
// (confirmed_owner) and the machine node that speaks for it (node_id),
// once, in one transaction.
//
// The node is the machine node bound to the machine whose join link owner
// is the machine's owner (or any, for a machine nobody owns); with several,
// the one seen last. A node whose link owner differs is not trusted with
// the machine: it may be the real computer's node after an administrator's
// transfer, or another computer's node that reported this one's
// fingerprint, and nothing here tells them apart.
//
// The confirmed owner stays the current owner when no machine node is
// bound or one joined with the owner's link. Otherwise: if the audit log
// shows an administrator gave the machine to someone (by its id or a name
// it had), it is the owner of the links its nodes joined with when they
// agree (so giving it back restores them), else none; without such an
// entry, none. Either way a takeover made before this upgrade does not
// survive it.
func migrateMachineConfirmation(db *sql.DB) error {
	var existed int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('machines') WHERE name='confirmed_owner'`).Scan(&existed); err != nil {
		return err
	}
	if existed > 0 {
		// Databases from a preview of this change had confirmed_owner
		// without node_id.
		return addColumns(db, "machines", [][2]string{{"node_id", "TEXT NOT NULL DEFAULT ''"}})
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := addColumns(tx, "machines", [][2]string{{"confirmed_owner", "TEXT NOT NULL DEFAULT ''"}, {"node_id", "TEXT NOT NULL DEFAULT ''"}}); err != nil {
		return err
	}
	// The owner of the links its machine nodes joined with, when they all
	// agree; NULL when none is bound or they differ (a node of another
	// person's link may have reported this machine's fingerprint).
	const joinOwner = `(SELECT CASE WHEN COUNT(DISTINCT e.owner)=1 THEN MAX(e.owner) END FROM agents a JOIN enrollments e ON e.id=a.enrolled_by
	   WHERE a.machine_id=machines.id AND a.harness='machine')`
	const matched = `EXISTS (SELECT 1 FROM agents a JOIN enrollments e ON e.id=a.enrolled_by
	   WHERE a.machine_id=machines.id AND a.harness='machine' AND e.owner=machines.owner)`
	const bound = `EXISTS (SELECT 1 FROM agents a WHERE a.machine_id=machines.id AND a.harness='machine')`
	for _, q := range []string{
		`UPDATE machines SET node_id=COALESCE((SELECT a.id FROM agents a LEFT JOIN enrollments e ON e.id=a.enrolled_by
		   WHERE a.machine_id=machines.id AND a.harness='machine' AND (machines.owner='' OR COALESCE(e.owner,'')=machines.owner)
		   ORDER BY a.last_seen_at DESC LIMIT 1),'')`,
		`UPDATE machines SET confirmed_owner=owner`,
		// Given to someone by an administrator: back to the join owner.
		`UPDATE machines SET confirmed_owner=COALESCE(` + joinOwner + `,'')
		 WHERE owner!='' AND NOT ` + matched + `
		   AND EXISTS (SELECT 1 FROM audit_log l WHERE l.action='machine.owner' AND (l.target=machines.id OR l.target=machines.name))`,
		// Bound nodes, none of the owner's link, and no transfer on record:
		// nothing to confirm the owner with.
		`UPDATE machines SET confirmed_owner=''
		 WHERE owner!='' AND confirmed_owner=owner AND ` + bound + ` AND NOT ` + matched,
	} {
		if _, err := tx.Exec(q); err != nil {
			return err
		}
	}
	return tx.Commit()
}
