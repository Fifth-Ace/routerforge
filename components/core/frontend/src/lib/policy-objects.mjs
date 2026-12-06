// Presentation helpers: native list selection is explicit; existing pins are
// never advanced by inventory refresh. The backend remains authoritative.
export function nativeKey(value) { return String(value || '').split('@')[0]; }
export function nativePin(value, response) {
  const key = nativeKey(value);
  if (response?.schemaVersion !== 1 || response.ref !== key ||
      !['unpinned','current','stale'].includes(response.status) ||
      !/^[a-f0-9]{64}$/.test(response.sha256 || '') ||
      response.pin !== `${key}@${response.sha256}` ||
      !Number.isInteger(response.count) || response.count < 0) {
    throw Error('INVALID_REFERENCE_RESPONSE');
  }
  return response.pin;
}
export async function savePolicyCatalogue({request,headers,body,onPreview}) {
  const preview=await request('/preview',{method:'POST',headers,body});
  if(typeof preview?.candidate?.etag!=='string' || !preview.candidate.etag) throw Error('INVALID_PREVIEW');
  onPreview(preview);
  return request('/save',{method:'POST',headers:{...headers,'X-RF-Confirm':'SAVE_DRAFT','X-RF-Preview':preview.candidate.etag},body});
}
