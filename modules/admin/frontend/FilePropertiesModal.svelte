<script>
  import SharedProperties from '$lib/files/FilePropertiesModal.svelte';
  import { getAdminFileHash, adminFileDownloadURL } from '$lib/api.js';
  export let entry = null;
  export let writable = true;
  export let locale = 'ru';
  export let onClose = () => {};
  export let onEdit = () => {};
  export let onApplyMode = async () => {};
</script>
<SharedProperties {entry} {writable} {locale} {onClose} {onEdit} {onApplyMode}
  onHash={getAdminFileHash} downloadURL={entry?.kind === 'file' ? adminFileDownloadURL(entry.path) : null}/>
