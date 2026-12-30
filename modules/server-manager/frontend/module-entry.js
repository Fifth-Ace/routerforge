import { mount } from 'svelte';
import ModuleApp from './ModuleApp.svelte';

export function mountModule(target) {
  return mount(ModuleApp, { target });
}
