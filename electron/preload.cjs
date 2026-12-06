const { contextBridge, ipcRenderer, webUtils } = require('electron');
const invoke = (channel, ...args) => ipcRenderer.invoke(channel, ...args);
const subscribe = (channel, callback) => {
  const handler = (_, value) => callback(value);
  ipcRenderer.on(channel, handler);
  return () => ipcRenderer.removeListener(channel, handler);
};
contextBridge.exposeInMainWorld('doraread', {
  cloud: process.argv.includes('--doraread-cloud'),
  platform: process.platform,
  collectAssets: path => invoke('collect-assets', path),
  localLinks: () => invoke('local-links'),
  linkLocal: (cloudPath, file, version) => invoke('link-local', cloudPath, file, version),
  mirrorLocal: (cloudPath, content, version) => invoke('mirror-local', cloudPath, content, version),
  listDocuments: () => invoke('list-documents'),
  createDocument: title => invoke('create-document', title),
  bootstrap: () => invoke('bootstrap'),
  pendingFiles: () => invoke('pending-files'),
  open: () => invoke('open'),
  openPaths: paths => invoke('open-paths', paths),
  reopen: path => invoke('reopen', path),
  relative: (from, target) => invoke('relative', from, target),
  refresh: path => invoke('refresh', path),
  save: (path, content, version) => invoke('save', path, content, version),
  saveAs: (path, content) => invoke('save-as', path, content),
  saveDocument: (path, state) => invoke('save-document', path, state),
  savePrefs: prefs => invoke('save-prefs', prefs),
  saveSession: session => invoke('save-session', session),
  removeRecent: path => invoke('remove-recent', path),
  pinRecent: path => invoke('pin-recent', path),
  exportFile: payload => invoke('export', payload),
  importAnnotations: path => invoke('import-annotations', path),
  reveal: path => invoke('reveal', path),
  external: url => invoke('external', url),
  copy: text => invoke('copy', text),
  windowControl: action => invoke('window-control', action),
  pathForFile: file => webUtils.getPathForFile(file),
  onCommand: callback => subscribe('command', callback),
  onFiles: callback => subscribe('files-opened', callback),
  onFileChanged: callback => subscribe('file-changed', callback),
  closeReady: () => invoke('close-ready'),
});
