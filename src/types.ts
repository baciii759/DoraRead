export interface Anchor { page?: number; quote: string; start: number; prefix: string; suffix: string }
export interface Message { id: string; text: string; author: string; createdAt: number; editedAt?: number }
export interface Thread { id: string; anchor: Anchor; resolved: boolean; messages: Message[]; createdAt: number }
export interface Bookmark { id: string; anchor: Anchor; createdAt: number }
export interface Highlight { id: string; anchor: Anchor; createdAt: number }
export interface PDFViewState { page: number; zoom: 'fit-width' | 'fit-page' | number; rotation: number }
export interface DocumentState { pdf?: PDFViewState; comments: Thread[]; bookmarks: Bookmark[]; highlights?: Highlight[]; scroll: number }
export interface PDFPage { number: number; start: number; end: number; label: string; width: number; height: number }
export interface PDFOutline { title: string; page: number; level: number }
export interface PDFMetadata { hash: string; sourceFile: string; bytes: number; pages: PDFPage[]; outline: PDFOutline[]; hasText: boolean; draftId?: string }
export interface ReaderDocument {
  kind?: 'pdf'; pdf?: PDFMetadata; sourceURL?: string; sourceData?: string; originPdf?: string;
  path: string; name: string; content: string; version: string; modifiedAt: number;
  assetBase: string; state: DocumentState; readonly: boolean;
}
export interface LibraryDocument { path: string; name: string; title: string; kind?: 'pdf'; version: string; modifiedAt: number; openedAt: number; readonly: boolean; scroll: number; commentsCount: number; pageCount?: number }
export interface Recent { path: string; name: string; title: string; openedAt: number; pinned: boolean }
export interface Preferences {
  theme: 'light' | 'dark' | 'sepia' | 'system'; fontSize: number; lineHeight: number;
  contentWidth: number; fontFamily: 'sans' | 'serif' | 'mono'; sidebar: boolean;
  comments: boolean; author: string; restoreSession: boolean; showLineNumbers: boolean;
}
export interface Heading { id: string; text: string; level: number }
export interface RemoteSnapshot { sequence: number; documents: ReaderDocument[]; prefs: Preferences; recents: Recent[] }
export interface OpenResult { files: ReaderDocument[]; errors: string[]; recents: Recent[] }
export interface Session { paths: string[]; active: string | null }
export interface Bootstrap { prefs: Preferences; recents: Recent[]; session: Session; welcomePath: string; warning: string; dark: boolean; unsynced?: boolean }
export interface SelectionInfo { anchor: Anchor; x: number; y: number }
export interface ReaderHandle {
  zoom?: (delta: number) => void;
  jump: (anchor: Anchor) => boolean;
  capture: () => SelectionInfo | null;
  currentAnchor: () => Anchor | null;
  exportText?: () => string;
  exportHTML: () => Promise<string>;
  scrollToHeading: (id: string) => void;
}
declare global {
  interface Window {
    doraread: {
      cloud?: boolean;
      platform?: 'darwin' | 'win32' | 'linux' | string;
      collectAssets?(path: string): Promise<{ path: string; data: string }[]>;
      localLinks?(): Promise<Record<string, { path: string; version: string }>>;
      linkLocal?(cloudPath: string, path: string, version: string): Promise<boolean>;
      mirrorLocal?(cloudPath: string, content: string, version: string): Promise<{ version: string; content?: string; conflict?: boolean } | null>;
      openBrowserFiles?(files: File[]): Promise<OpenResult>;
      onRemoteChange?(callback: (value: RemoteSnapshot) => void): () => void;
      listDocuments(): Promise<LibraryDocument[]>;
      createDocument(title: string): Promise<{ document: ReaderDocument; recents: Recent[] } | null>;
      bootstrap(): Promise<Bootstrap>;
      pendingFiles(): Promise<string[]>;
      open(): Promise<OpenResult>;
      openPaths(paths: string[]): Promise<OpenResult>;
      reopen(path: string): Promise<OpenResult>;
      relative(from: string, target: string): Promise<OpenResult>;
      refresh(path: string): Promise<ReaderDocument>;
      save(path: string, content: string, version: string): Promise<ReaderDocument>;
      saveAs(path: string, content: string): Promise<{ document: ReaderDocument; recents: Recent[] } | null>;
      saveDocument(path: string, state: DocumentState): Promise<boolean>;
      savePrefs(prefs: Partial<Preferences>): Promise<Preferences>;
      saveSession(session: Session): Promise<boolean>;
      removeRecent(path: string): Promise<Recent[]>;
      pinRecent(path: string): Promise<Recent[]>;
      exportFile(payload: { path: string; format: 'pdf' | 'html' | 'annotations' | 'print'; html?: string; css?: string; name?: string; state?: DocumentState; documentHash?: string }): Promise<string | null>;
      importAnnotations(path: string): Promise<DocumentState | null>;
      reveal(path: string): Promise<void>;
      external(url: string): Promise<void>;
      copy(text: string): Promise<boolean>;
      windowControl?(action: 'minimize' | 'maximize' | 'close'): Promise<boolean>;
      pathForFile(file: File): string;
      onCommand(callback: (command: string) => void): () => void;
      onFiles(callback: (result: OpenResult) => void): () => void;
      onFileChanged(callback: (value: { path: string; missing: boolean; localContent?: string; baseVersion?: string }) => void): () => void;
      closeReady(): Promise<boolean>;
    };
  }
}
