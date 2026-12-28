import { describe, expect, it } from 'vitest';
import { errorMessage } from './errorMessage';

describe('errorMessage', () => {
  it('returns the message of an error', () => {
    expect(errorMessage(new Error('Docker is not running.'))).toBe('Docker is not running.');
  });

  it('falls back for an empty error and for a value that is not an error', () => {
    expect(errorMessage(new Error(''))).toBe('The backend gave no reason.');
    expect(errorMessage('boom')).toBe('The backend gave no reason.');
    expect(errorMessage(undefined)).toBe('The backend gave no reason.');
  });
});
