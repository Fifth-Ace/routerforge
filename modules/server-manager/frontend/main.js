import './module.css';
import { mountModule } from './module-entry.js';

const root = document.getElementById('app');
if (root) mountModule(root);
