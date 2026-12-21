import { Show } from 'solid-js';

import { errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { showNotice } from '@/sessionActions';
import { answerShareAsset, assetQuestions } from '@/share';

/** One question per attachment of a shared project: copy it into the cloud as well? */
export function ShareAssetPrompt() {
  const q = () => assetQuestions()[0];
  const answer = (a: 'no' | 'once' | 'always') => void answerShareAsset(a).catch((e) => showNotice(errorText(e), 'error'));
  return (
    <Show when={q()}>
      {(x) => (
        <div class="notice banner info share-asset" role="alertdialog" aria-label={t('shareAsset.title')}>
          <Icon name="cloud" size={16} />
          <span class="banner-text">
            <strong>{t('shareAsset.title')}</strong> {t('shareAsset.text', { name: x().original })}
            <Show when={assetQuestions().length > 1}>
              <small class="muted"> {t('shareAsset.more', { count: assetQuestions().length - 1 })}</small>
            </Show>
          </span>
          <button type="button" class="btn sm" onClick={() => answer('no')}>{t('shareAsset.no')}</button>
          <button type="button" class="btn sm" onClick={() => answer('once')}>{t('shareAsset.once')}</button>
          <button type="button" class="btn sm primary" onClick={() => answer('always')}>{t('shareAsset.always')}</button>
        </div>
      )}
    </Show>
  );
}
