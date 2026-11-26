import { createCloudBridge } from './cloud/bridge';
export const nativeFolio = window.folio;
export const isDesktop = !!nativeFolio;
export const isCloud = !nativeFolio || !!nativeFolio.cloud;
export const folio = isCloud ? createCloudBridge(nativeFolio) : nativeFolio;
document.documentElement.dataset.platform = isDesktop ? 'desktop' : 'web';
document.documentElement.dataset.storage = isCloud ? 'cloud' : 'local';
