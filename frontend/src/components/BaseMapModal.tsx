import React from 'react';
import { Modal } from './ui';
import {
  BASE_MAPS,
  BASE_MAP_GROUPS,
  BASE_MAP_IDS,
  BaseMapGroup,
  BaseMapId,
} from '../map/basemaps';
import { useOffline } from '../offline/store';
import styles from './BaseMapModal.module.css';

interface BaseMapModalProps {
  isOpen: boolean;
  onClose: () => void;
  activeBaseMap: BaseMapId;
  onSelect: (id: BaseMapId) => void;
  onOpenOffline: () => void;
}

function idsInGroup(group: BaseMapGroup): BaseMapId[] {
  return BASE_MAP_IDS.filter((id) => BASE_MAPS[id].group === group);
}

/**
 * The base map picker.
 *
 * A modal rather than the button's old binary flip: five maps do not toggle. One
 * section per provider, the same two forms across each, so the buttons carry
 * only what varies between them -- and the one in use is filled with ink rather
 * than marked beside.
 */
export const BaseMapModal: React.FC<BaseMapModalProps> = ({
  isOpen,
  onClose,
  activeBaseMap,
  onSelect,
  onOpenOffline,
}) => {
  const { area } = useOffline();
  const offlineActive = activeBaseMap === 'osm-offline';

  const choose = (id: BaseMapId) => {
    onSelect(id);
    onClose();
  };

  return (
    <Modal isOpen={isOpen} onClose={onClose} size="narrow" title="Base map">
      <div className={styles.groups}>
        {BASE_MAP_GROUPS.map((group) => (
          <section key={group}>
            <h4 className={styles.heading}>{group.toUpperCase()}</h4>

            <div className={styles.options}>
              {idsInGroup(group).map((id) => {
                const isActive = id === activeBaseMap;

                return (
                  <button
                    key={id}
                    type="button"
                    className={[styles.option, isActive ? styles.active : '']
                      .filter(Boolean)
                      .join(' ')}
                    aria-pressed={isActive}
                    onClick={() => choose(id)}
                  >
                    {BASE_MAPS[id].variant}
                  </button>
                );
              })}
            </div>
          </section>
        ))}

        {/*
          * The stored map is chosen like the others, once an area is stored;
          * its settings (what is stored) sit beside it.
          */}
        <section aria-label="Offline">
          <h4 className={styles.heading}>OFFLINE</h4>

          <div className={`${styles.options} ${styles.offline}`}>
            <button
              type="button"
              className={[styles.option, offlineActive ? styles.active : '']
                .filter(Boolean)
                .join(' ')}
              aria-pressed={offlineActive}
              disabled={!area}
              title={area ? undefined : 'Download an area in the settings first'}
              onClick={() => choose('osm-offline')}
            >
              {BASE_MAPS['osm-offline'].variant}
            </button>
            <button
              type="button"
              className={`${styles.option} ${styles.settings}`}
              aria-label="Offline settings"
              title="Offline settings"
              onClick={() => {
                onClose();
                onOpenOffline();
              }}
            >
              <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <circle cx="12" cy="12" r="3" />
                <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
              </svg>
            </button>
          </div>
        </section>
      </div>
    </Modal>
  );
};
