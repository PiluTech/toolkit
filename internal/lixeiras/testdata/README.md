# Fixtures do `lixeiras`

- `mac/info_img_exfat.xml`, `mac/list_external_img.xml`, `mac/info_root.xml`: saídas REAIS (macOS 26, 2026-12-21) de
  `diskutil info -plist` e `diskutil list -plist external`, de um volume exFAT de uma imagem criada e desmontada pelo teste
  e do volume do sistema. UUIDs trocados por `00000000-0000-0000-0000-000000000000`, nome do ponto de montagem por `/Volumes/TKTEST`
  e o nome do snapshot por `SINTETICO`. Nenhum dado da máquina de origem.
- Os demais fixtures (Linux `lsblk`, Windows PowerShell, variações do macOS: SSD APFS, NTFS somente leitura, disco interno)
  são SINTÉTICOS, escritos a partir do formato documentado. **A VERIFICAR em máquina real/VM**: trocar pelas saídas reais
  no smoke de `docs/lixeiras.md`.
- `mac/info_apfs.xml`, `mac/list_external_apfs.xml`: saídas REAIS de um volume APFS de uma imagem (contêiner sintetizado `disk7` sobre a loja
  física `disk6s1`); só os discos da imagem foram mantidos e todos os UUIDs viraram `00000000-0000-0000-0000-000000000000`.
