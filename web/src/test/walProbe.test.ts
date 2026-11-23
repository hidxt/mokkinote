import { describe, expect, it } from "vitest";
import { probeSqliteFile, probeSqliteHeaderBytes } from "@/components/migration/walProbe";

function buildSqliteHeader(writeVersion: number, readVersion: number, pageSize = 4096): Uint8Array<ArrayBuffer> {
  const bytes = new Uint8Array(new ArrayBuffer(64));
  const magic = "SQLite format 3\0";
  for (let i = 0; i < magic.length; i++) {
    bytes[i] = magic.charCodeAt(i);
  }
  bytes[16] = (pageSize >> 8) & 0xff;
  bytes[17] = pageSize & 0xff;
  bytes[18] = writeVersion;
  bytes[19] = readVersion;
  return bytes;
}

describe("walProbe (32-byte SQLite header WAL detection)", () => {
  it("identifies SQLite 3 rollback journal mode (bytes 18-19 == 1)", () => {
    const res = probeSqliteHeaderBytes(buildSqliteHeader(1, 1, 4096));
    expect(res.isSqlite).toBe(true);
    expect(res.walModeDetected).toBe(false);
    expect(res.pageSize).toBe(4096);
  });

  it("detects SQLite 3 WAL mode (bytes 18-19 == 2) via both bytes and File/Blob API", async () => {
    const header = buildSqliteHeader(2, 2, 8192);
    const syncRes = probeSqliteHeaderBytes(header);
    expect(syncRes.isSqlite).toBe(true);
    expect(syncRes.walModeDetected).toBe(true);
    expect(syncRes.pageSize).toBe(8192);

    const file = new File([header], "memos_prod.db", { type: "application/octet-stream" });
    const asyncRes = await probeSqliteFile(file);
    expect(asyncRes.isSqlite).toBe(true);
    expect(asyncRes.walModeDetected).toBe(true);
  });

  it("rejects non-SQLite files and short buffers", () => {
    const garbage = new TextEncoder().encode("NOT A SQLITE DATABASE HEADER AT ALL 1234567890");
    expect(probeSqliteHeaderBytes(garbage).isSqlite).toBe(false);
    expect(probeSqliteHeaderBytes(new Uint8Array(10)).isSqlite).toBe(false);
  });
});
