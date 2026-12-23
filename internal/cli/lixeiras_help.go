package cli

import (
	"github.com/PiluTech/toolkit/internal/diagfmt"
	"github.com/PiluTech/toolkit/internal/msg"
)

// lixHelp é a ajuda dos comandos `lixeiras` e `lixeiras limpar` nos três idiomas (TOOLKIT_LANG/LANG). O português vem do pacote
// msg; en e es ficam aqui, juntos, para ninguém mudar um sem ver os outros.
type lixHelp struct {
	short, long, limparShort, limparLong                string
	flagJSON, flagVolume, flagIncluir, flagDry, flagSim string
	flagOutra                                           string
}

func lixHelpFor(l diagfmt.Lang) lixHelp {
	T := func(pt, en, es string) string { return diagfmt.T(l, pt, en, es) }
	return lixHelp{
		short: T(msg.LixeirasShort, "Find trash folders and system leftovers on external SSDs and USB sticks (read only)", "Busca papeleras y restos del sistema en SSD externos y memorias USB (solo lectura)"),
		long: T(msg.LixeirasLong+" "+msg.LixeirasTab,
			"Looks, at the ROOT of each mounted external SSD, USB stick and card, for the hidden folders left behind when files are deleted ($RECYCLE.BIN, RECYCLER, RECYCLED, .Trashes, .Trash-<uid>, .Trash) and for system leftovers (.Spotlight-V100, .fseventsd, .TemporaryItems, .DS_Store, ._*), whichever system created the folder. Shows the folder, the system it came from, its size and item count. System Volume Information, lost+found, FOUND.nnn and .DocumentRevisions-V100 are only shown and NEVER deleted. This command only reads: nothing is deleted, mounted, ejected or elevated, and the system disk, other volumes of the same physical disk, network shares and system images are refused when in doubt. Links and mount points inside the folders are never followed. NTFS on macOS is read-only: it shows up, but cannot be cleaned here. To delete, use `toolkit lixeiras limpar` or the \"External-disk trash folders\" tab of the screen (`toolkit tui`).",
			"Busca, en la RAÍZ de cada SSD externo, memoria USB y tarjeta montados, las carpetas ocultas que quedan al borrar archivos ($RECYCLE.BIN, RECYCLER, RECYCLED, .Trashes, .Trash-<uid>, .Trash) y los restos del sistema (.Spotlight-V100, .fseventsd, .TemporaryItems, .DS_Store, ._*), sea cual sea el sistema que creó la carpeta. Muestra la carpeta, el sistema de origen, el tamaño y el número de elementos. System Volume Information, lost+found, FOUND.nnn y .DocumentRevisions-V100 solo se muestran y NUNCA se borran. Este comando solo lee: no se borra, monta, expulsa ni eleva nada, y el disco del sistema, otros volúmenes del mismo disco físico, redes e imágenes del sistema se rechazan ante la duda. Los enlaces y puntos de montaje dentro de las carpetas nunca se siguen. NTFS en macOS es de solo lectura: aparece, pero no se puede limpiar aquí. Para borrar, use `toolkit lixeiras limpar` o la pestaña \"Papeleras de discos externos\" de la pantalla (`toolkit tui`)."),
		limparShort: T(msg.LimparShort, "Delete the marked trash folders and system leftovers of an external SSD or USB stick (deleted for good)", "Borra las papeleras y restos del sistema marcados de un SSD externo o memoria USB (se borra definitivamente)"),
		limparLong: T(msg.LimparLong+" "+msg.LimparUndo,
			"Shows the plan (volume, folder, system of origin, items and size) of what is marked only, and deletes after a confirmation typed with the volume name. Deletes item by item, without following links and without crossing into another disk; it never elevates and never changes permissions. Trash of another account or computer is never marked and --sim does not include it: name it with --outra-conta. --incluir adds system leftovers from the list (.Spotlight-V100, .fseventsd, .TemporaryItems, .DS_Store, ._*). --dry-run only shows. Without a terminal, only with --sim and --volume. Everything goes for good: it does not move to another trash. There is no undo.",
			"Muestra el plan (volumen, carpeta, sistema de origen, elementos y tamaño) solo de lo marcado y borra tras una confirmación escrita con el nombre del volumen. Borra elemento por elemento, sin seguir enlaces y sin cruzar a otro disco; nunca eleva ni cambia permisos. La papelera de otra cuenta u ordenador nunca viene marcada y --sim no la incluye: nómbrela con --outra-conta. --incluir añade restos del sistema de la lista (.Spotlight-V100, .fseventsd, .TemporaryItems, .DS_Store, ._*). --dry-run solo muestra. Sin terminal, solo con --sim y --volume. Todo se borra definitivamente: no va a otra papelera. No hay forma de deshacer."),
		flagJSON:    T(msg.FlagLixeirasJSON, "JSON output (volumes, entries, refusals and notes)", "salida en JSON (volúmenes, entradas, rechazos y notas)"),
		flagVolume:  T(msg.FlagLixeirasVolume, "read only the volume mounted at this path (it must be an external volume from the listing)", "lee solo el volumen montado en esta ruta (debe ser un volumen externo del listado)"),
		flagIncluir: T(msg.FlagLimparIncluir, "system leftover to delete as well, by its name in the list (repeatable): .Spotlight-V100, .fseventsd, .TemporaryItems, .DS_Store, ._*", "resto del sistema a borrar también, por su nombre de la lista (repetible): .Spotlight-V100, .fseventsd, .TemporaryItems, .DS_Store, ._*"),
		flagOutra:   T(msg.FlagLimparOutra, "trash of another account or computer to delete as well, by the exact name shown in the plan (repeatable; requires --volume)", "papelera de otra cuenta u ordenador a borrar también, por el nombre exacto que muestra el plan (repetible; exige --volume)"),
		flagDry:     T(msg.FlagLimparDry, "show the plan and delete nothing", "muestra el plan y no borra nada"),
		flagSim:     T(msg.FlagLimparSim, "confirm without typing (requires --volume; this is the confirmation for people without a terminal)", "confirma sin escribir (exige --volume; es la confirmación de quien no tiene terminal)"),
	}
}
