import { render } from 'solid-js/web';

import { App } from '@/App';
import { installBackClose } from '@/backClose';
import { installExternalLinks } from '@/externalLinks';
import '@/settings';
import '@/styles.css';
import '@/workspace.css';
import '@/agentcfg.css';
import '@/skills.css';
import '@/extras.css';
import '@/more.css';
import '@/browser.css';
import '@/images.css';
import '@/taskmaster.css';
import '@/tailscale.css';
import '@/importer.css';
import '@/usage.css';
import '@/sidebar.css';
import '@/coda.css';
import '@/worktrees.css';
import '@/cloudruns.css';
import '@/chatview.css';
import '@/chattools.css';
import '@/mobile.css';

installExternalLinks();
installBackClose();

render(() => <App />, document.getElementById('root')!);
