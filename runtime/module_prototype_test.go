// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package runtime

const prototypeModule = `
function merge(target: any, source: any): any {
  for (const key in source) {
    if (source[key] !== null && typeof source[key] === "object") {
      if (target[key] === undefined) target[key] = {};
      merge(target[key], source[key]);
    } else {
      target[key] = source[key];
    }
  }
  return target;
}

export function assigned(user: any): boolean {
  return Object.assign({}, user).admin === true;
}
export function looped(user: any): boolean {
  const copy: any = {};
  for (const key of Object.keys(user)) copy[key] = user[key];
  return copy.admin === true;
}
export function merged(user: any): boolean {
  return merge({}, user).admin === true;
}
// A deep merge must not change objects that have nothing to do with it.
export function others(user: any): boolean {
  try { merge({}, user); } catch (e) { /* refused */ }
  return ({} as any).admin === true;
}
// The key itself is data like any other.
export function kept(user: any): string {
  return JSON.stringify(Object.assign({}, user));
}
`

// Whoever sends facts must not be able to give objects in a module properties that
// they do not have.
func (s *RuntimeTestSuite) TestFactsCannotPolluteThePrototype() {
	exec := s.newTempPackExecutor(map[string]string{
		"lib.ts": prototypeModule,
		"policy.sentrie": `namespace proto

policy p {
  fact user: document
  use { assigned, looped, merged, others, kept } from "./lib" as lib

  rule assigned = { yield lib.assigned(user) }
  rule looped = { yield lib.looped(user) }
  rule merged = { yield lib.merged(user) }
  rule others = { yield lib.others(user) }
  rule kept = { yield lib.kept(user) }

  export decision of assigned
  export decision of looped
  export decision of merged
  export decision of others
  export decision of kept
}
`,
	})
	admin := map[string]any{"admin": true}
	for name, user := range map[string]map[string]any{
		"__proto__":   {"__proto__": admin},
		"constructor": {"constructor": map[string]any{"prototype": admin}},
	} {
		for _, rule := range []string{"assigned", "looped", "merged", "others"} {
			out, err := exec.ExecRule(s.T().Context(), "proto", "p", rule, map[string]any{"user": user})
			if err != nil { // a merge into the prototype may throw, which grants nothing
				s.Equal("merged", rule, "%s: %v", name, err)
				continue
			}
			granted, ok := out.Decision.Value.BoolValue()
			s.True(ok, "%s: %s", name, rule)
			s.False(granted, "%s: %s", name, rule)
		}
	}

	out, err := exec.ExecRule(s.T().Context(), "proto", "p", "kept", map[string]any{"user": map[string]any{"__proto__": admin}})
	s.Require().NoError(err)
	s.Equal(`{"__proto__":{"admin":true}}`, out.Decision.Value.Any())
}

// What modules normally do with prototypes keeps working.
func (s *RuntimeTestSuite) TestModulesCanStillUsePrototypes() {
	exec := s.newTempPackExecutor(map[string]string{
		"lib.ts": `
class Animal { name = "cat"; sound() { return "?"; } }
class Cat extends Animal { sound() { return "meow " + super.sound(); } }
declare global { interface Array<T> { last(): T } }
Array.prototype.last = function () { return this[this.length - 1]; };

export function run(): string {
  const literal: any = { __proto__: { inherited: 1 } };
  const bare = Object.setPrototypeOf({ x: 1 }, null);
  const own: any = {};
  own.toString = () => "own";
  own.constructor = "c";
  return [
    new Cat().sound(), new Cat() instanceof Animal, literal.inherited,
    Object.getPrototypeOf(bare) === null, String(own), own.constructor,
    [1, 2, 3].last(), Object.create({ y: 2 }).y,
  ].join(",");
}
`,
		"policy.sentrie": `namespace proto

policy p {
  use { run } from "./lib" as lib
  rule works = { yield lib.run() }
  export decision of works
}
`,
	})
	out, err := exec.ExecRule(s.T().Context(), "proto", "p", "works", map[string]any{})
	s.Require().NoError(err)
	s.Equal("meow ?,true,1,true,own,c,3,2", out.Decision.Value.Any())
}
