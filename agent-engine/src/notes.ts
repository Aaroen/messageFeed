export interface NoteUploadResult {
  uploaded: boolean;
  location?: string;
  reason?: string;
}

export interface NoteExportAdapter {
  readonly name: string;
  isConfigured(): boolean;
  putNote(relativePath: string, markdownContent: string): Promise<NoteUploadResult>;
}

/**
 * Reserved Obsidian WebDAV adapter.
 * Intentionally inactive until OBSIDIAN_WEBDAV_URL + credentials are explicitly configured.
 */
export class WebDAVNoteAdapter implements NoteExportAdapter {
  readonly name = "obsidian_webdav";
  private readonly baseUrl: string;

  constructor(options?: { baseUrl?: string }) {
    this.baseUrl = (options?.baseUrl || process.env.OBSIDIAN_WEBDAV_URL || "").trim().replace(/\/+$/, "");
  }

  isConfigured(): boolean {
    return this.baseUrl.length > 0;
  }

  async putNote(relativePath: string, _markdownContent: string): Promise<NoteUploadResult> {
    if (!this.isConfigured()) {
      return {
        uploaded: false,
        reason: "webdav_not_configured",
      };
    }
    return {
      uploaded: false,
      location: `${this.baseUrl}/${relativePath.replace(/^\/+/, "")}`,
      reason: "webdav_upload_deferred_until_phase4_activation",
    };
  }
}
