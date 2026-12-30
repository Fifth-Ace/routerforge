import './module.css';
import { mount } from 'svelte';
import ModuleApp from './ModuleApp.svelte';

export function mountModule(target) {
  return mount(ModuleApp, { target });
}

const root = document.getElementById('app');
if (root) mountModule(root);
