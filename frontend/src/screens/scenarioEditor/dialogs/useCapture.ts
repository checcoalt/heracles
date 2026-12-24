import { useEffect, useRef, useState } from 'react';
import { saveBlob } from '../../../api/download';

/** High enough to keep UI text crisp. */
const BITS_PER_SECOND = 8_000_000;
/** Containers tried in order of preference. */
const TYPES = ['video/webm;codecs=vp9', 'video/webm', 'video/mp4'];

/** The first container this browser can record, or undefined. */
function supportedType(): string | undefined {
  return typeof MediaRecorder === 'undefined'
    ? undefined
    : TYPES.find((t) => MediaRecorder.isTypeSupported(t));
}

/**
 * Records the editor's tab as a video: the browser asks what to share, the header shows the time
 * and Stop, and Stop downloads `<scenario>.webm`. Ending the share from the browser stops too.
 */
export function useCapture(scenario: string, onError: (text: string) => void) {
  const [seconds, setSeconds] = useState<number>();
  const recorder = useRef<MediaRecorder | null>(null);

  // A running clock while recording.
  const recording = seconds !== undefined;
  useEffect(() => {
    if (!recording) return;
    const t = setInterval(() => {
      setSeconds((s) => (s === undefined ? s : s + 1));
    }, 1000);
    return () => {
      clearInterval(t);
    };
  }, [recording]);

  const start = async () => {
    const type = supportedType();
    if (!type || !('getDisplayMedia' in navigator.mediaDevices)) {
      onError('This browser cannot record the screen.');
      return;
    }
    let stream: MediaStream;
    try {
      stream = await navigator.mediaDevices.getDisplayMedia({
        video: { frameRate: 60 },
        audio: false,
        preferCurrentTab: true,
      } as DisplayMediaStreamOptions);
    } catch {
      // The user chose not to share: nothing to say.
      return;
    }
    const chunks: Blob[] = [];
    const rec = new MediaRecorder(stream, { mimeType: type, videoBitsPerSecond: BITS_PER_SECOND });
    rec.ondataavailable = (e) => {
      if (e.data.size > 0) chunks.push(e.data);
    };
    rec.onstop = () => {
      stream.getTracks().forEach((t) => {
        t.stop();
      });
      recorder.current = null;
      setSeconds(undefined);
      saveBlob(new Blob(chunks, { type }), `${scenario}.${type.startsWith('video/mp4') ? 'mp4' : 'webm'}`);
    };
    // Stopping the share from the browser's own bar ends the recording too.
    stream.getVideoTracks()[0]?.addEventListener('ended', () => {
      if (rec.state !== 'inactive') rec.stop();
    });
    rec.start(1000);
    recorder.current = rec;
    setSeconds(0);
  };

  const stop = () => {
    if (recorder.current && recorder.current.state !== 'inactive') recorder.current.stop();
  };

  return { seconds, start, stop };
}
