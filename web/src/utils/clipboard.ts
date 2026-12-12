export async function copyText(text: string): Promise<void> {
  if (!navigator.clipboard?.writeText) {
    throw new Error('Clipboard is not available');
  }
  await navigator.clipboard.writeText(text);
}
