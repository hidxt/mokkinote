import { useEffect, useState } from "react";
import { fetchAuthenticatedAttachmentBlobUrl } from "@/api/attachments";
import { revokeObjectUrl } from "@/lib/sessionSignal";

/**
 * Fetches an authenticated photo via fetch(Bearer) -> Blob ObjectURL.
 * Works identically for both plain and S9-encrypted attachments, and revokes the
 * ObjectURL immediately on unmount (as well as synchronously on logout via sessionSignal).
 */
export function useAuthenticatedPhotoUrl(
  attachmentId?: string | null,
  options?: { thumbnail?: boolean },
): { url: string | null; loading: boolean; error: boolean } {
  const [url, setUrl] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState(false);
  const thumbnail = options?.thumbnail ?? false;

  useEffect(() => {
    if (!attachmentId) {
      setUrl(null);
      setLoading(false);
      setError(false);
      return;
    }

    const ctrl = new AbortController();
    let createdUrl: string | null = null;
    setLoading(true);
    setError(false);

    fetchAuthenticatedAttachmentBlobUrl(attachmentId, { thumbnail, signal: ctrl.signal })
      .then((blobUrl) => {
        if (ctrl.signal.aborted) {
          revokeObjectUrl(blobUrl);
          return;
        }
        createdUrl = blobUrl;
        setUrl(blobUrl);
      })
      .catch(() => {
        if (!ctrl.signal.aborted) {
          setError(true);
          setUrl(null);
        }
      })
      .finally(() => {
        if (!ctrl.signal.aborted) setLoading(false);
      });

    return () => {
      ctrl.abort();
      if (createdUrl) {
        revokeObjectUrl(createdUrl);
      }
    };
  }, [attachmentId, thumbnail]);

  return { url, loading, error };
}
