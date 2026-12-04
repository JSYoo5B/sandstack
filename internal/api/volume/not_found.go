package volume

import "net/http"

func writeVolumeNotFound(w http.ResponseWriter, volumeID string) {
	writeFault(w, http.StatusNotFound, "itemNotFound", "Volume "+volumeID+" could not be found.")
}

func writeSnapshotNotFound(w http.ResponseWriter, snapshotID string) {
	writeFault(w, http.StatusNotFound, "itemNotFound", "Snapshot "+snapshotID+" could not be found.")
}

func writeBackupNotFound(w http.ResponseWriter, backupID string) {
	writeFault(w, http.StatusNotFound, "itemNotFound", "Backup "+backupID+" could not be found.")
}

func writeVolumeTypeNotFound(w http.ResponseWriter, selector string) {
	if isUUIDLike(selector) {
		writeFault(w, http.StatusNotFound, "itemNotFound", "Volume type "+selector+" could not be found.")
		return
	}
	writeFault(w, http.StatusNotFound, "itemNotFound", "Volume type with name "+selector+" could not be found.")
}
