// SPDX-License-Identifier: Apache-2.0
// The page Cryptography (spec 112, D20): what protects the instance, as it is in force now. It
// only shows; nothing on it changes anything.
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { api } from '../api';
import { ErrorNote, Loading } from '../components/ui';
import { TableBox } from '../components/table-box';
import { Notice } from '../components/notice';
import { useDates } from '../dates';
import {
  algorithmName,
  isPostQuantum,
  keyState,
  layerNames,
  moveStage,
  oldMailServers,
  secretsStage,
  type CryptographyPage,
} from './admin-cryptography-model';

const BYTES_PER_MIB = 1024;

function Signatures({ signing }: { signing: CryptographyPage['signing'] }) {
  const { t } = useTranslation();
  const dates = useDates();
  return (
    <section aria-labelledby="crypto-signatures">
      <h2 id="crypto-signatures">{t('cryptography.signaturesTitle')}</h2>
      <p>
        {t('cryptography.signaturesAlgorithm', {
          algorithm: algorithmName(signing.algorithm),
          standard: signing.standard,
          category: signing.category,
          publicKey: signing.public_key_bytes,
          signature: signing.signature_bytes,
        })}
      </p>
      {signing.switched ? (
        <p>{t('cryptography.switched', { seq: signing.from_seq ?? 0 })}</p>
      ) : (
        <Notice kind="info">{t(`cryptography.waiting_${signing.waiting_for ?? 'next_checkpoint'}`)}</Notice>
      )}
      <TableBox>
        <table>
          <thead>
            <tr>
              <th>{t('cryptography.colKey')}</th>
              <th>{t('cryptography.colAlgorithm')}</th>
              <th>{t('cryptography.colFrom')}</th>
              <th>{t('cryptography.colMade')}</th>
              <th>{t('cryptography.colState')}</th>
            </tr>
          </thead>
          <tbody>
            {signing.keys.map((k) => (
              <tr key={`${k.from_seq}-${k.id}`}>
                <td>
                  <code>{k.id}</code>
                </td>
                <td>{algorithmName(k.algorithm)}</td>
                <td>{k.from_seq}</td>
                <td>{k.made_at ? dates.moment(k.made_at) : t('cryptography.madeWithInstance')}</td>
                <td>
                  <span className="lozenge">{t(`cryptography.key_${keyState(k)}`)}</span>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableBox>
    </section>
  );
}

function Files({ files }: { files: CryptographyPage['files'] }) {
  const { t } = useTranslation();
  const dates = useDates();
  const stage = moveStage(files);
  return (
    <section aria-labelledby="crypto-files">
      <h2 id="crypto-files">{t('cryptography.filesTitle')}</h2>
      <p>
        {t('cryptography.filesLayers', {
          inner: algorithmName(files.layers[0] ?? ''),
          outer: algorithmName(files.layers[1] ?? ''),
          derivation: algorithmName(files.key_commitment),
        })}
      </p>
      {stage === 'done' && <p>{t('cryptography.moveDone', { when: dates.moment(files.move.all_at) })}</p>}
      {stage === 'moving' && (
        <p>
          {t('cryptography.moveRunning', {
            seen: files.move.seen,
            total: files.move.total,
            moved: files.move.moved,
          })}
        </p>
      )}
      {stage === 'waiting' && <p className="muted">{t('cryptography.moveWaiting')}</p>}
    </section>
  );
}

function SecretsMove({ secrets }: { secrets: CryptographyPage['secrets'] }) {
  const { t } = useTranslation();
  const dates = useDates();
  const stage = secretsStage(secrets);
  if (stage === 'waiting') return <p className="muted">{t('cryptography.secretsMoveWaiting')}</p>;
  return (
    <p>
      {stage === 'checked'
        ? t('cryptography.secretsMoveChecked', {
            count: secrets.move.moved,
            when: dates.moment(secrets.move.checked_at),
          })
        : t('cryptography.secretsMoveRunning', { count: secrets.move.moved })}
      {secrets.move.left > 0 && <> {t('cryptography.secretsLeft', { count: secrets.move.left })}</>}
    </p>
  );
}

function SecretsAndPasswords({ page }: { page: CryptographyPage }) {
  const { t } = useTranslation();
  const p = page.passwords;
  return (
    <section aria-labelledby="crypto-secrets">
      <h2 id="crypto-secrets">{t('cryptography.secretsTitle')}</h2>
      <p>
        {t('cryptography.secrets', {
          layers: layerNames(page.secrets.layers),
          wrap: algorithmName(page.secrets.file_key_wrap),
        })}{' '}
        {t('cryptography.secretsKey', { id: page.secrets.key_id, count: page.secrets.keys_loaded })}
      </p>
      <SecretsMove secrets={page.secrets} />
      <p>
        {t('cryptography.passwords', {
          algorithm: algorithmName(p.algorithm),
          memory: p.memory_kib / BYTES_PER_MIB,
          time: p.time,
          threads: p.threads,
          salt: p.salt_bytes,
          hash: p.key_bytes,
        })}
      </p>
      <TableBox>
        <table>
          <thead>
            <tr>
              <th>{t('cryptography.colUse')}</th>
              <th>{t('cryptography.colAlgorithm')}</th>
              <th>{t('cryptography.colBits')}</th>
            </tr>
          </thead>
          <tbody>
            {page.symmetric.map((s) => (
              <tr key={s.use}>
                <td>{t(`cryptography.use_${s.use}`)}</td>
                <td>{algorithmName(s.algorithm)}</td>
                <td>{s.bits}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableBox>
    </section>
  );
}

function Outgoing({ outgoing }: { outgoing: CryptographyPage['outgoing'] }) {
  const { t } = useTranslation();
  const dates = useDates();
  const old = oldMailServers(outgoing);
  return (
    <section aria-labelledby="crypto-outgoing">
      <h2 id="crypto-outgoing">{t('cryptography.outgoingTitle')}</h2>
      {old.length > 0 && (
        <Notice kind="warning" title={t('cryptography.oldMailTitle', { count: old.length })}>
          {t('cryptography.oldMail', { hosts: old.map((d) => d.host).join(', ') })}
        </Notice>
      )}
      {outgoing.length === 0 ? (
        <p className="muted">{t('cryptography.outgoingNone')}</p>
      ) : (
        <TableBox>
          <table>
            <thead>
              <tr>
                <th>{t('cryptography.colKind')}</th>
                <th>{t('cryptography.colHost')}</th>
                <th>{t('cryptography.colVersion')}</th>
                <th>{t('cryptography.colExchange')}</th>
                <th>{t('cryptography.colSeen')}</th>
              </tr>
            </thead>
            <tbody>
              {outgoing.map((d) => (
                <tr key={`${d.kind}-${d.host}`}>
                  <td>{t(`cryptography.kind_${d.kind}`)}</td>
                  <td>{d.host}</td>
                  <td>{d.version}</td>
                  <td>
                    {d.key_exchange || t('cryptography.exchangeNone')}
                    {isPostQuantum(d) && <span className="lozenge">{t('cryptography.postQuantum')}</span>}
                    {/* Below the key exchange, so the table fits the column of the page. */}
                    <div className="muted">
                      <code>{d.cipher_suite}</code>
                    </div>
                  </td>
                  <td>{dates.moment(d.observed_at)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableBox>
      )}
    </section>
  );
}

function Incoming({ incoming }: { incoming: CryptographyPage['incoming'] }) {
  const { t } = useTranslation();
  return (
    <section aria-labelledby="crypto-incoming">
      <h2 id="crypto-incoming">{t('cryptography.incomingTitle')}</h2>
      <p>{t('cryptography.incoming')}</p>
      <p>
        {incoming.public_https ? t('cryptography.publicHttps') : t('cryptography.publicPlain')}{' '}
        {t('cryptography.trustedProxies', { count: incoming.trusted_proxies })}
      </p>
    </section>
  );
}

/** The page Cryptography, in the Security group of the administration. */
export function CryptographyTab() {
  const q = useQuery({
    queryKey: ['cryptography'],
    queryFn: () => api.get<CryptographyPage>('/admin/cryptography'),
  });
  if (q.error) return <ErrorNote error={q.error} />;
  if (!q.data) return <Loading />;
  const page = q.data;
  return (
    <>
      <Signatures signing={page.signing} />
      <Files files={page.files} />
      <SecretsAndPasswords page={page} />
      <Outgoing outgoing={page.outgoing} />
      <Incoming incoming={page.incoming} />
    </>
  );
}
