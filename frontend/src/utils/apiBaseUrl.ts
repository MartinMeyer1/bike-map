/**
 * Backend origin, shared by the PocketBase client, the tile layer and sharing.
 * In production the backend serves the frontend: same origin. In dev, Vite
 * (:3000) and PocketBase (:8090) are apart.
 */
export const API_BASE_URL: string = import.meta.env.PROD
  ? window.location.origin
  : import.meta.env.VITE_API_BASE_URL || 'http://localhost:8090';
