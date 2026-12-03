<script>
  import SharedEditor from '$lib/files/FileEditorDrawer.svelte';
  export let file = null;
  export let content = '';
  export let dirty = false;
  export let readOnly = false;
  export let busy = false;
  export let locale = 'ru';
  export let onSave = () => {};
  export let onClose = () => {};
</script>
<SharedEditor {file} bind:content {dirty} {readOnly} {busy} {locale} {onSave} {onClose}/>
