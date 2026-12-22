let audio: AudioContext | null = null;

/**
 * Two short notes for a request that waits for the person, who may be in another
 * tab. Browsers mute a page the person has not clicked in yet; then it stays
 * silent and only the title and the page show the request.
 */
export function playChime(): void {
  try {
    audio ??= new AudioContext();
    void audio.resume();
    const start = audio.currentTime;
    for (const [i, frequency] of [660, 880].entries()) {
      const note = audio.createOscillator();
      const volume = audio.createGain();
      note.frequency.value = frequency;
      const at = start + i * 0.18;
      volume.gain.setValueAtTime(0.0001, at);
      volume.gain.exponentialRampToValueAtTime(0.15, at + 0.02);
      volume.gain.exponentialRampToValueAtTime(0.0001, at + 0.3);
      note.connect(volume).connect(audio.destination);
      note.start(at);
      note.stop(at + 0.32);
    }
  } catch {
    // no sound on this device
  }
}
