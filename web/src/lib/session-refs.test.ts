import { describe, expect, it } from 'vitest';
import { decodeSessionRefURI, encodeSessionRef, formatSessionMention } from './session-refs';

describe('session-refs', () => {
  it('encodes, formats, and decodes session references', () => {
    const uri = encodeSessionRef('sess/1+abc');
    expect(decodeSessionRefURI(uri)).toBe('sess/1+abc');
    const mention = formatSessionMention('sess-2', 'Fix [tests] \\ now');
    expect(mention).toContain('@[Fix [tests\\] \\\\ now](chamber-session:');
    expect(decodeSessionRefURI('chamber-session:!!!')).toBeNull();
    expect(decodeSessionRefURI('https://example.com')).toBeNull();
  });
});
