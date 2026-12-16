// SPDX-License-Identifier: Apache-2.0
// The table of runs (PLT-118, PLT-120), shared by the Run log tab of the Automation screen and the
// Runs tab of one rule (PLT-170): the date and time, the run's own number, the rule, its status and
// how long it took, a button that opens a row to show each step, and under the table what each
// status means. The rule's own tab leaves out the column of the rule.
import { Fragment, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { IconChevronDown, IconChevronRight } from '../../components/icons';
import { TableBox, TableEmpty } from '../../components/table-box';
import { useDates } from '../../dates';
import { Link } from '../../router';
import { tookParts, type Took } from './automation-model';
import { RunStepPages } from './run-step-pages';
import {
  RUN_STATUSES,
  stepLines,
  stepNote,
  type LoggedRun,
  type LoggedStep,
  type StepLine,
} from './run-types';

const MARK_SIZE = 16;

/** How long something took, in words. */
export function useTookWords(): (ms: number | null | undefined) => string {
  const { t } = useTranslation();
  return (ms) => {
    const took: Took | null = tookParts(ms ?? null);
    if (!took) return t('automation.tookUnknown');
    if (took.unit === 'ms') return t('automation.tookMs', { count: took.value });
    if (took.unit === 's') return t('automation.tookSeconds', { value: took.value });
    return t('automation.tookMinutes', { minutes: took.value, seconds: took.seconds });
  };
}

/** How a run is named to someone who cannot see the table: by its number, or for an old run by its day. */
function useRunWords(): { open: (run: LoggedRun) => string; stepsOf: (run: LoggedRun) => string } {
  const { t } = useTranslation();
  const dates = useDates();
  return {
    open: (run) =>
      run.number === null
        ? t('automation.openRunUnnumbered', { when: dates.moment(run.created_at) })
        : t('automation.openRun', { number: run.number }),
    stepsOf: (run) =>
      run.number === null
        ? t('automation.stepsOfUnnumbered', { when: dates.moment(run.created_at) })
        : t('automation.stepsOf', { number: run.number }),
  };
}

/** What happened at a step: its state, how many lines it gathers when it was told with counts, and why. */
function StepOutcome({ step }: { step: LoggedStep }) {
  const { t } = useTranslation();
  const note = stepNote(step.note);
  const state = t(`automation.step_${step.state}`, { defaultValue: step.state });
  return (
    <>
      {step.count !== undefined && step.count > 1
        ? t('automation.stepCounted', { state, count: step.count })
        : state}
      {note && (
        <span className="muted">
          {' '}
          {note.key === 'found'
            ? t('automation.note_found', { count: note.count })
            : t(`automation.note_${note.key}`)}
        </span>
      )}
    </>
  );
}

function StepRow({
  line,
  opened,
  onShowPages,
}: {
  line: StepLine;
  opened: boolean;
  onShowPages: () => void;
}) {
  const { t } = useTranslation();
  const tookWords = useTookWords();
  const { step } = line;
  return (
    <tr>
      <td>{line.label}</td>
      <td>{t(`rules2.action_${step.action}`, { defaultValue: step.action })}</td>
      <td>
        <StepOutcome step={step} />
      </td>
      <td>
        {line.showPages > 0 ? (
          <button
            type="button"
            aria-expanded={opened}
            aria-controls={`step-pages-${step.place}`}
            onClick={onShowPages}
          >
            {t('automation.showEachPage')}
            <span className="visually-hidden"> {t('automation.showEachPageOf', { step: line.label })}</span>
          </button>
        ) : step.page_hidden ? (
          <span className="muted">{t('automation.pageHidden')}</span>
        ) : (
          (step.page_title ?? '')
        )}
      </td>
      <td>{step.took_ms === undefined ? '' : tookWords(step.took_ms)}</td>
    </tr>
  );
}

/** What a run did, step by step: what it did or skipped and why, and how long each took (PLT-118). */
function Steps({ run }: { run: LoggedRun }) {
  const { t } = useTranslation();
  const words = useRunWords();
  const [shown, setShown] = useState<string | null>(null);
  if (run.steps.length === 0) {
    return <p className="muted">{run.page_hidden ? t('automation.pageHidden') : t('automation.noSteps')}</p>;
  }
  return (
    <table className="run-steps-table">
      <caption className="visually-hidden">{words.stepsOf(run)}</caption>
      <thead>
        <tr>
          <th scope="col">{t('automation.step')}</th>
          <th scope="col">{t('automation.action')}</th>
          <th scope="col">{t('automation.whatHappened')}</th>
          <th scope="col">{t('automation.page')}</th>
          <th scope="col">{t('automation.took')}</th>
        </tr>
      </thead>
      <tbody>
        {stepLines(run.steps).map((line, i) => (
          <Fragment key={`${line.step.place ?? line.step.index}-${i}`}>
            <StepRow
              line={line}
              opened={shown !== null && shown === line.step.place}
              onShowPages={() => setShown(shown === line.step.place ? null : (line.step.place ?? null))}
            />
            {shown !== null && shown === line.step.place && line.showPages > 0 && (
              <tr id={`step-pages-${shown}`}>
                <td colSpan={5}>
                  <RunStepPages run={run} place={shown} />
                </td>
              </tr>
            )}
          </Fragment>
        ))}
      </tbody>
    </table>
  );
}
function RunRow({
  run,
  showRule,
  showPages,
  columns,
  opened,
  onToggle,
}: {
  run: LoggedRun;
  showRule: boolean;
  /** The column of the pages a sweep looked at, there when a run of the table is a sweep. */
  showPages: boolean;
  columns: number;
  opened: boolean;
  onToggle: () => void;
}) {
  const { t } = useTranslation();
  const dates = useDates();
  const tookWords = useTookWords();
  const words = useRunWords();
  const stepsId = `run-steps-${run.id}`;
  return (
    <>
      <tr className={opened ? 'run-row is-open' : 'run-row'}>
        <td className="run-open">
          <button
            type="button"
            className="icon"
            aria-expanded={opened}
            aria-controls={opened ? stepsId : undefined}
            aria-label={words.open(run)}
            title={words.open(run)}
            onClick={onToggle}
          >
            {opened ? <IconChevronDown size={MARK_SIZE} /> : <IconChevronRight size={MARK_SIZE} />}
          </button>
        </td>
        <td>
          <time dateTime={run.created_at}>{dates.moment(run.created_at)}</time>
        </td>
        <td>{run.number ?? t('automation.noNumber')}</td>
        {showRule && (
          <td>
            <Link href={`/rules/${run.rule_id}`}>{run.rule_name}</Link>
          </td>
        )}
        <td>
          <span className={run.status === 'done' ? 'lozenge neutral' : 'lozenge'}>
            {t(`automation.status_${run.status}`, { defaultValue: run.status })}
          </span>
        </td>
        {showPages && (
          <td>
            {run.sweep
              ? t('automation.sweepPages', { count: run.sweep.looked_at, acted: run.sweep.acted })
              : ''}
          </td>
        )}
        <td>{tookWords(run.took_ms)}</td>
      </tr>
      {opened && (
        <tr id={stepsId} className="run-steps">
          <td colSpan={columns}>
            <Steps run={run} />
          </td>
        </tr>
      )}
    </>
  );
}

/** What each status of a run means, in a section that opens and shuts (PLT-120). */
export function RunStatusHelp() {
  const { t } = useTranslation();
  return (
    <details className="run-status-help">
      <summary>{t('automation.statusHelpTitle')}</summary>
      <dl>
        {RUN_STATUSES.map((status) => (
          <Fragment key={status}>
            <dt>{t(`automation.status_${status}`)}</dt>
            <dd>{t(`automation.statusHelp_${status}`)}</dd>
          </Fragment>
        ))}
      </dl>
    </details>
  );
}

export function RunTable({
  runs,
  showRule,
  empty,
  caption,
  after,
}: {
  runs: LoggedRun[];
  /** The column of the rule: the Automation screen shows it, the tab of one rule does not. */
  showRule: boolean;
  /** The sentence of a table with no run in it (PLT-120). */
  empty: string;
  caption: string;
  /** What stands under the table before the explanation of the statuses, such as Show more. */
  after?: ReactNode;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());
  const showPages = runs.some((run) => run.sweep !== undefined);
  const columns = 5 + (showRule ? 1 : 0) + (showPages ? 1 : 0);
  const toggle = (id: string) =>
    setOpen((now) => {
      const next = new Set(now);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  return (
    <>
      <TableBox>
        <table className="airy run-table">
          <caption className="visually-hidden">{caption}</caption>
          <thead>
            <tr>
              <th scope="col">
                <span className="visually-hidden">{t('automation.openRow')}</span>
              </th>
              <th scope="col">{t('automation.when')}</th>
              <th scope="col">{t('automation.run')}</th>
              {showRule && <th scope="col">{t('automation.rule')}</th>}
              <th scope="col">{t('automation.status')}</th>
              {showPages && <th scope="col">{t('automation.pages')}</th>}
              <th scope="col">{t('automation.took')}</th>
            </tr>
          </thead>
          <tbody>
            {runs.length === 0 && <TableEmpty columns={columns}>{empty}</TableEmpty>}
            {runs.map((run) => (
              <RunRow
                key={run.id}
                run={run}
                showRule={showRule}
                showPages={showPages}
                columns={columns}
                opened={open.has(run.id)}
                onToggle={() => toggle(run.id)}
              />
            ))}
          </tbody>
        </table>
      </TableBox>
      {after}
      <RunStatusHelp />
    </>
  );
}
