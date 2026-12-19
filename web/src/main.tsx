import { render } from 'solid-js/web';

import { App } from '@/App';
import '@/settings';
import '@/styles.css';
import '@/workspace.css';
import '@/agentcfg.css';
import '@/extras.css';
import '@/more.css';
import '@/browser.css';
import '@/images.css';

render(() => <App />, document.getElementById('root')!);
