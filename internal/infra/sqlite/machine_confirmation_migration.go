package sqlite

import "database/sql"

// migrateMachineConfirmation adds the owner each computer agreed to
// (confirmed_owner) and the machine node that speaks for it (node), once.
//
// The node is the one machine node bound to the machine, if there is
// exactly one. The confirmed owner is the owner of the link that node
// joined with. Where that is unknown, the current owner is kept as
// confirmed unless the audit log shows an administrator gave the machine
// to someone: then it stays unconfirmed (owner-only controls refused) until
// the computer confirms its owner, so a takeover made before this upgrade
// does not survive it.
func migrateMachineConfirmation(db *sql.DB) error {
	var existed int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('machines') WHERE name='confirmed_owner'`).Scan(&existed); err != nil {
		return err
	}
	if existed > 0 {
		return addColumns(db, "machines", [][2]string{{"node", "TEXT NOT NULL DEFAULT ''"}})
	}
	if err := addColumns(db, "machines", [][2]string{{"confirmed_owner", "TEXT NOT NULL DEFAULT ''"}, {"node", "TEXT NOT NULL DEFAULT ''"}}); err != nil {
		return err
	}
	for _, q := range []string{
		`UPDATE machines SET node=(SELECT a.name FROM agents a WHERE a.machine_id=machines.id AND a.harness='machine')
		 WHERE (SELECT COUNT(*) FROM agents a WHERE a.machine_id=machines.id AND a.harness='machine')=1`,
		`UPDATE machines SET confirmed_owner=owner`,
		// The owner of the link the machine node joined with, where known
		// and different: an administrator moved it since.
		`UPDATE machines SET confirmed_owner=(SELECT e.owner FROM agents a JOIN enrollments e ON e.id=a.enrolled_by WHERE a.name=machines.node)
		 WHERE node!='' AND COALESCE((SELECT e.owner FROM agents a JOIN enrollments e ON e.id=a.enrolled_by WHERE a.name=machines.node),'') NOT IN ('', machines.owner)`,
		// Transferred on the hub, with no join owner to fall back on.
		`UPDATE machines SET confirmed_owner=''
		 WHERE owner!='' AND confirmed_owner=owner
		   AND EXISTS (SELECT 1 FROM audit_log l WHERE l.action='machine.owner' AND l.target=machines.name)
		   AND COALESCE((SELECT e.owner FROM agents a JOIN enrollments e ON e.id=a.enrolled_by WHERE a.name=machines.node),'')!=machines.owner`,
	} {
		if _, err := db.Exec(q); err != nil {
			return err
		}
	}
	return nil
}
