package sqlite

import "database/sql"

// migrateWakeBusy moves wakes made before their busy policy was kept
// (inputs.wake_busy, v0.24.20) to queue: they were made with skip only
// because it was the default, and a skip chosen on purpose looks the same,
// so those flip too. Wakes that say what they chose are left alone, so it
// runs once in effect, on every open.
func migrateWakeBusy(db *sql.DB) error {
	_, err := db.Exec(`UPDATE automations
		SET inputs=json_set(CASE WHEN inputs='' THEN '{}' ELSE inputs END, '$.wake_busy', 'queue'), skip_if_busy=0
		WHERE kind='wake' AND (inputs='' OR (json_valid(inputs) AND json_extract(inputs, '$.wake_busy') IS NULL))`)
	return err
}
