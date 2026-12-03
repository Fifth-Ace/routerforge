// Accept only a raw SHA256 digest, the OpenSSH canonical form, or one complete
// ssh-keygen -lf line. Never fold case in the digest or silently pick a key
// from several lines.
export function normalizeFingerprint(value) {
  const text = String(value ?? '').trim();
  const single = /^(?:SHA256:)?([A-Za-z0-9+/]{43})$/.exec(text);
  if (single) return 'SHA256:' + single[1];
  const line = /^\d+\s+SHA256:([A-Za-z0-9+/]{43})(?:[ \t]+[^\r\n]*)?$/.exec(text);
  if (line && !/[\r\n]/.test(text) && (text.match(/SHA256:/g)||[]).length === 1) return 'SHA256:' + line[1];
  return '';
}
export const fingerprintCommand = "ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub -E sha256";
export async function copyFingerprintCommand() {
  if (navigator.clipboard && window.isSecureContext) {
    try { await navigator.clipboard.writeText(fingerprintCommand); return true; } catch {}
  }
  const area = document.createElement('textarea');
  area.value = fingerprintCommand;
  area.setAttribute('readonly','');
  area.style.position = 'fixed'; area.style.left = '-9999px';
  document.body.appendChild(area); area.select();
  try { return document.execCommand('copy'); } catch { return false; } finally { area.remove(); }
}
