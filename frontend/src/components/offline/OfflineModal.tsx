import React, { useCallback, useEffect, useState } from 'react';
import { Modal } from '../ui';
import { useAppContext } from '../../hooks';
import { removeArea } from '../../offline/area';
import { cancelArea, updateTrails, useJobs } from '../../offline/jobs';
import { removeTrails } from '../../offline/trails';
import { setOffline, useOffline } from '../../offline/store';
import { formatBytes } from '../../offline/size';
import styles from './offlineModal.module.css';

/**
 * Safari on iOS deletes what a site stored once it goes 7 days without a
 * visit, unless the site is on the Home Screen. It alone sets
 * navigator.standalone: false in a tab, true once installed.
 */
const IN_IOS_TAB = (navigator as { standalone?: boolean }).standalone === false;

interface OfflineModalProps {
  isOpen: boolean;
  onClose: () => void;
  /** Hands the map over to the area picker, which starts the download. */
  onPickArea: () => void;
}

/**
 * Offline maps: the trails (every trail of the world, small), the area (base
 * map and terrain, large), and the switch that makes the map read them.
 * Downloads run in offline/jobs.ts and survive the dialog being closed.
 */
export const OfflineModal: React.FC<OfflineModalProps> = ({ isOpen, onClose, onPickArea }) => {
  const { user } = useAppContext();
  const { mode, trails, area } = useOffline();
  const jobs = useJobs();
  const areaTransfer = jobs.area.transfer;
  const trailsTransfer = jobs.trails.transfer;
  const [storage, setStorage] = useState<{ usage: number; quota: number } | null>(null);

  const measureStorage = useCallback(() => {
    void navigator.storage
      ?.estimate?.()
      .then(({ usage = 0, quota = 0 }) => setStorage({ usage, quota }));
  }, []);

  // Measured once files are written or deleted: a download ends (jobs) after
  // its leftovers are removed, a removal when its promise settles.
  useEffect(() => {
    if (isOpen) {
      measureStorage();
    }
  }, [isOpen, jobs, measureStorage]);

  return (
    <Modal isOpen={isOpen} onClose={onClose} size="default" eyebrow="OFFLINE" title="Offline maps">
      <div className={styles.sections}>
        <section>
          <h4 className={styles.heading}>TRAILS</h4>

          <p className={styles.body}>
            {trails
              ? `${formatBytes(trails.bytes)} stored, updated when the app opens online.`
              : 'Every trail, so they draw without a connection. A few megabytes.'}
          </p>

          {trailsTransfer && <Progress {...trailsTransfer} />}

          <div className={styles.actions}>
            <button
              type="button"
              className={`${styles.button} ${styles.primary}`}
              disabled={trailsTransfer !== null}
              onClick={() => void updateTrails()}
            >
              {trails ? 'UPDATE' : 'DOWNLOAD'}
            </button>
            {trails && (
              <button
                type="button"
                className={styles.button}
                disabled={trailsTransfer !== null}
                onClick={() => void removeTrails().then(measureStorage)}
              >
                REMOVE
              </button>
            )}
          </div>

          {jobs.trails.error && <p className={styles.error}>{jobs.trails.error}</p>}
        </section>

        <section>
          <h4 className={styles.heading}>AREA</h4>

          <p className={styles.body}>
            {area
              ? `${formatBytes(area.bytes)} stored.`
              : 'The map underneath: streets, water, land cover, hillshade and contour lines, cut to an area you choose.'}
          </p>

          {areaTransfer && (
            <>
              <p className={styles.body}>
                Downloading the {areaTransfer.label}… It continues if you close this window.
              </p>
              <Progress {...areaTransfer} />
            </>
          )}

          {!user && !area && <p className={styles.hint}>Sign in to download an area.</p>}

          <div className={styles.actions}>
            {areaTransfer ? (
              <button type="button" className={styles.button} onClick={cancelArea}>
                CANCEL
              </button>
            ) : area ? (
              <button type="button" className={styles.button} onClick={() => void removeArea().then(measureStorage)}>
                REMOVE
              </button>
            ) : (
              <button
                type="button"
                className={`${styles.button} ${styles.primary}`}
                disabled={!user}
                onClick={onPickArea}
              >
                CHOOSE AREA
              </button>
            )}
          </div>

          {jobs.area.error && <p className={styles.error}>{jobs.area.error}</p>}
        </section>

        {IN_IOS_TAB && (
          <p className={styles.hint}>
            Add BikeMap to your Home Screen (Share, then Add to Home Screen): Safari deletes the
            maps of a site you have not opened for 7 days.
          </p>
        )}

        <section>
          <h4 className={styles.heading}>OFFLINE MODE</h4>

          <p className={styles.body}>
            {area
              ? 'Draws the map from what is stored here and asks the network for nothing.'
              : 'Available once an area has been downloaded.'}
          </p>

          <Switch
            label="Use the stored map"
            on={mode}
            disabled={!area}
            onChange={(on) => setOffline({ mode: on })}
          />

          {mode && !trails && (
            <p className={styles.hint}>No trails stored, so no trails will be drawn.</p>
          )}
        </section>

        {storage && storage.quota > 0 && (
          <section>
            <h4 className={styles.heading}>STORAGE</h4>
            <p className={styles.body}>
              {formatBytes(storage.usage)} used of {formatBytes(storage.quota)} available.
            </p>
            <Progress received={storage.usage} total={storage.quota} />
          </section>
        )}
      </div>
    </Modal>
  );
};

const Progress: React.FC<{ received: number; total: number }> = ({ received, total }) => (
  <div className={styles.progress}>
    <div
      className={styles.progressFill}
      style={{ width: `${total > 0 ? Math.min(100, (received / total) * 100) : 0}%` }}
    />
  </div>
);

interface SwitchProps {
  label: string;
  on: boolean;
  disabled?: boolean;
  onChange: (on: boolean) => void;
}

const Switch: React.FC<SwitchProps> = ({ label, on, disabled, onChange }) => (
  <label className={[styles.switch, disabled ? styles.switchOff : ''].filter(Boolean).join(' ')}>
    <input
      type="checkbox"
      checked={on}
      disabled={disabled}
      onChange={(event) => onChange(event.target.checked)}
    />
    <span>{label}</span>
  </label>
);
