export const MC_COLORS: { code: string; name: string; hex: string }[] = [
  { code: '0', name: 'Black', hex: '#000000' },
  { code: '1', name: 'Dark Blue', hex: '#0000AA' },
  { code: '2', name: 'Dark Green', hex: '#00AA00' },
  { code: '3', name: 'Dark Aqua', hex: '#00AAAA' },
  { code: '4', name: 'Dark Red', hex: '#AA0000' },
  { code: '5', name: 'Dark Purple', hex: '#AA00AA' },
  { code: '6', name: 'Gold', hex: '#FFAA00' },
  { code: '7', name: 'Gray', hex: '#AAAAAA' },
  { code: '8', name: 'Dark Gray', hex: '#555555' },
  { code: '9', name: 'Blue', hex: '#5555FF' },
  { code: 'a', name: 'Green', hex: '#55FF55' },
  { code: 'b', name: 'Aqua', hex: '#55FFFF' },
  { code: 'c', name: 'Red', hex: '#FF5555' },
  { code: 'd', name: 'Light Purple', hex: '#FF55FF' },
  { code: 'e', name: 'Yellow', hex: '#FFFF55' },
  { code: 'f', name: 'White', hex: '#FFFFFF' },
];

const COLOR_HEX_MAP: Record<string, string> = Object.fromEntries(MC_COLORS.map((c) => [c.code, c.hex]));

export interface MotdSegment {
  text: string;
  color: string;
  bold: boolean;
  italic: boolean;
  underline: boolean;
  strikethrough: boolean;
  obfuscated: boolean;
}

export function parseMinecraftMotdLine(input: string): MotdSegment[] {
  const segments: MotdSegment[] = [];
  let color = '#AAAAAA';
  let bold = false;
  let italic = false;
  let underline = false;
  let strikethrough = false;
  let obfuscated = false;
  let buf = '';

  const flush = () => {
    if (buf.length > 0) {
      segments.push({ text: buf, color, bold, italic, underline, strikethrough, obfuscated });
      buf = '';
    }
  };

  for (let i = 0; i < input.length; i++) {
    const ch = input[i];
    if (ch === '&' && input[i + 1] === '#' && /^#[0-9a-fA-F]{6}/.test(input.slice(i + 1, i + 8))) {
      flush();
      color = input.slice(i + 1, i + 8).toUpperCase();
      bold = false;
      italic = false;
      underline = false;
      strikethrough = false;
      obfuscated = false;
      i += 7;
      continue;
    }
    if ((ch === '§' || ch === '&') && i + 1 < input.length) {
      const code = input[i + 1].toLowerCase();
      if (code === 'x' && i + 13 < input.length) {
        const sub = input.slice(i + 2, i + 14);
        const m = sub.match(
          /^[§&]([0-9a-fA-F])[§&]([0-9a-fA-F])[§&]([0-9a-fA-F])[§&]([0-9a-fA-F])[§&]([0-9a-fA-F])[§&]([0-9a-fA-F])$/,
        );
        if (m) {
          flush();
          color = `#${m[1]}${m[2]}${m[3]}${m[4]}${m[5]}${m[6]}`.toUpperCase();
          bold = false;
          italic = false;
          underline = false;
          strikethrough = false;
          obfuscated = false;
          i += 13;
          continue;
        }
      }
      if (COLOR_HEX_MAP[code]) {
        flush();
        color = COLOR_HEX_MAP[code];
        bold = false;
        italic = false;
        underline = false;
        strikethrough = false;
        obfuscated = false;
        i += 1;
        continue;
      }
      if (code === 'l') {
        flush();
        bold = true;
        i += 1;
        continue;
      }
      if (code === 'o') {
        flush();
        italic = true;
        i += 1;
        continue;
      }
      if (code === 'n') {
        flush();
        underline = true;
        i += 1;
        continue;
      }
      if (code === 'm') {
        flush();
        strikethrough = true;
        i += 1;
        continue;
      }
      if (code === 'k') {
        flush();
        obfuscated = true;
        i += 1;
        continue;
      }
      if (code === 'r') {
        flush();
        color = '#AAAAAA';
        bold = false;
        italic = false;
        underline = false;
        strikethrough = false;
        obfuscated = false;
        i += 1;
        continue;
      }
    }
    buf += ch;
  }
  flush();
  return segments;
}

export function decodeServerPropertiesMotd(raw: string): [string, string] {
  const unescaped = raw.replace(/\\u00a7/gi, '§').replace(/\\n/g, '\n');
  const parts = unescaped.split('\n');
  return [parts[0] || '', parts.slice(1).join(' ')];
}

export function encodeServerPropertiesMotd(line1: string, line2: string, multiline: boolean): string {
  const combined = multiline && line2.length > 0 ? `${line1}\\n${line2}` : line1;
  return combined.replace(/§/g, '\\u00A7');
}

export function stripFormattingCodes(text: string): string {
  return text
    .replace(/&#[0-9a-fA-F]{6}/g, '')
    .replace(/[§&]x(?:[§&][0-9a-fA-F]){6}/gi, '')
    .replace(/[§&][0-9a-fklmnor]/gi, '');
}

export function centerMotdLine(line: string): string {
  const trimmed = line.replace(/^\s+|\s+$/g, '');
  const visibleLen = stripFormattingCodes(trimmed).length;
  const targetChars = 44;
  if (visibleLen >= targetChars) return trimmed;
  const pad = Math.floor((targetChars - visibleLen) / 2);
  return ' '.repeat(pad) + trimmed;
}

const OBFUSCATED_CHARS = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789!@#$%&*';

export function scrambleText(text: string, tick: number): string {
  let out = '';
  for (let i = 0; i < text.length; i++) {
    if (text[i] === ' ') {
      out += ' ';
    } else {
      const idx = (tick * 7 + i * 13 + text.charCodeAt(i)) % OBFUSCATED_CHARS.length;
      out += OBFUSCATED_CHARS[idx];
    }
  }
  return out;
}
