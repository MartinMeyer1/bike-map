import React, { useEffect, useState } from 'react';
import type { LngLatBounds } from 'maplibre-gl';
import { useMap } from '../../map/useMap';
import { estimate, formatArea, formatBytes } from '../../offline/size';
import styles from './areaPicker.module.css';

interface AreaPickerProps {
  /** Whether the trail panel is over the map's left edge, so the bar clears it. */
  hasSidebar: boolean;
  onConfirm: (bbox: string) => void;
  onCancel: () => void;
}

/** The view as minLon,minLat,maxLon,maxLat, within what the server accepts. */
function toBbox(bounds: LngLatBounds): string {
  const lon = (v: number) => Math.min(Math.max(v, -180), 180).toFixed(5);
  const lat = (v: number) => Math.min(Math.max(v, -85.05), 85.05).toFixed(5);
  return [lon(bounds.getWest()), lat(bounds.getSouth()), lon(bounds.getEast()), lat(bounds.getNorth())].join(',');
}

/**
 * Framing the area to download.
 *
 * The selection is the view itself rather than a rectangle drawn inside it:
 * panning and zooming is what the reader is already fluent in, and a box with
 * handles on a touchscreen is not. What you can see is what you get.
 */
export const AreaPicker: React.FC<AreaPickerProps> = ({ hasSidebar, onConfirm, onCancel }) => {
  const map = useMap();
  const [bbox, setBbox] = useState(() => toBbox(map.getBounds()));

  useEffect(() => {
    const update = () => setBbox(toBbox(map.getBounds()));
    map.on('move', update);
    return () => {
      map.off('move', update);
    };
  }, [map]);

  const cost = estimate(bbox);

  return (
    <>
      {/* Traces the edge of what will be downloaded, which is the view. */}
      <div className={styles.frame} aria-hidden="true" />

      <div
        className={[styles.bar, hasSidebar ? styles.besideSidebar : ''].filter(Boolean).join(' ')}
        role="dialog"
        aria-label="Choose an area to download"
      >
        <div className={styles.readout}>
          <span className={styles.label}>AREA</span>
          <span className={styles.value}>{formatArea(cost.squareKm)}</span>
          <span className={[styles.value, cost.tooLarge ? styles.over : ''].filter(Boolean).join(' ')}>
            ≈ {formatBytes(cost.bytes)}
          </span>
        </div>

        <p className={styles.hint}>
          {cost.tooLarge
            ? 'Too large. Zoom in to frame a smaller area.'
            : 'Pan and zoom to frame the area, then confirm. The size is a guide.'}
        </p>

        <div className={styles.actions}>
          <button type="button" className={styles.button} onClick={onCancel}>
            CANCEL
          </button>
          <button
            type="button"
            className={[styles.button, styles.primary].join(' ')}
            disabled={cost.tooLarge}
            onClick={() => onConfirm(bbox)}
          >
            USE THIS VIEW
          </button>
        </div>
      </div>
    </>
  );
};
