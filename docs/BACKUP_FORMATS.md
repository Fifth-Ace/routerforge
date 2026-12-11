# Backup archive formats

RFF is the full Entware archive format. RFUB is the encrypted selective-backup format. RFOM is the separate offline migration format. See [Backup Center](BACKUP_CENTER_EN.md) for usage.

## RFUB v1 wire format

All integer fields big-endian. Header `RFUB-ENC-1\n` followed by 32 uniformly random salt bytes. Derive a 32-byte per-archive AES key with HKDF-SHA256 using the raw random 32-byte user key as IKM, header salt as salt and ASCII info `RouterForge UBR v1 AES-256-GCM` (no NUL). Standard AES-256-GCM, 16-byte tag, 12-byte nonce (`0x00000000 || uint64(record_index)`), record index starts at zero. Each record is `uint32(plaintext_length) || ciphertext || tag`. AAD is `header || uint64(record_index) || uint32(plaintext_length)`. Full data records are 65536 bytes, except at most one short last data record. A zero-length authenticated final record is mandatory, followed by physical EOF. No other trailing bytes or streams. Limits on count, length and total are enforced. The decrypted payload is exactly selective-backup TAR.GZ with its final schema-1 manifest. Wrong key, damaged/reordered/duplicated records, truncation and trailing bytes are rejected. This is a new versioned framing using standard primitives, not an externally audited encryption format. Keep independently verified copies and test recovery before relying on an archive as your sole backup.
