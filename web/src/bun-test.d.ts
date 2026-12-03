declare module "bun:test" {
  export function afterAll(fn: () => void | Promise<void>): void;
  export function beforeAll(fn: () => void | Promise<void>): void;
  export function expect(actual: unknown): {
    toBe(expected: unknown): void;
  };
  export function test(name: string, fn: () => void | Promise<void>): void;
}
