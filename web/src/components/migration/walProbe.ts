/**
 * Pure frontend 32-byte SQLite file header probe.
 * Reads ONLY the first 32 bytes (zero full-file memory allocation) to validate:
 * 1) Bytes 0..15: ASCII magic header "SQLite format 3\0"
 * 2) Byte 18 (file format write version) & Byte 19 (file format read version):
 *    - 1 = legacy rollback journal
 *    - 2 = WAL (Write-Ahead Logging) mode
 */
export interface SqliteHeaderProbeResult {
  isSqlite: boolean;
  walModeDetected: boolean;
  writeVersion: number;
  readVersion: number;
  pageSize: number;
  error?: string;
}

const SQLITE_MAGIC = "SQLite format 3\0";

export function probeSqliteHeaderBytes(bytes: Uint8Array): SqliteHeaderProbeResult {
  if (bytes.byteLength < 32) {
    return {
      isSqlite: false,
      walModeDetected: false,
      writeVersion: 0,
      readVersion: 0,
      pageSize: 0,
      error: "File is shorter than 32 bytes",
    };
  }

  for (let i = 0; i < SQLITE_MAGIC.length; i++) {
    if (bytes[i] !== SQLITE_MAGIC.charCodeAt(i)) {
      return {
        isSqlite: false,
        walModeDetected: false,
        writeVersion: 0,
        readVersion: 0,
        pageSize: 0,
        error: "Invalid SQLite 3 magic header",
      };
    }
  }

  const rawPageSize = ((bytes[16]! << 8) | bytes[17]!) >>> 0;
  const pageSize = rawPageSize === 1 ? 65536 : rawPageSize;
  const writeVersion = bytes[18]!;
  const readVersion = bytes[19]!;
  const walModeDetected = writeVersion === 2 || readVersion === 2;

  return {
    isSqlite: true,
    walModeDetected,
    writeVersion,
    readVersion,
    pageSize,
  };
}

export async function probeSqliteFile(file: Blob): Promise<SqliteHeaderProbeResult> {
  const slice = file.slice(0, 32);
  let buf: ArrayBuffer;
  if (typeof slice.arrayBuffer === "function") {
    buf = await slice.arrayBuffer();
  } else {
    buf = await new Promise<ArrayBuffer>((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(reader.result as ArrayBuffer);
      reader.onerror = () => reject(new Error("Failed to read file header"));
      reader.readAsArrayBuffer(slice);
    });
  }
  return probeSqliteHeaderBytes(new Uint8Array(buf));
}
