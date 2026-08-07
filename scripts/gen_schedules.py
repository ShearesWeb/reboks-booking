#!/usr/bin/env python3
"""Regenerate config/schedules/*.csv priorities from the training timetable.
Reads each day's existing rows (venue/sub/activity/hours = WHAT to book, kept
byte-exact) and rewrites ONLY the priority column per the clash-rank model in
docs/superpowers/specs/2026-07-29-schedule-priority-rewrite-design.md.
Run from the repo root:  python3 scripts/gen_schedules.py"""
import csv

DAYS = ['monday', 'tuesday', 'wednesday', 'thursday', 'friday', 'saturday', 'sunday']

def group_of(venue, sub):
    if 'Stadium' in venue: return 'stadium'
    if 'Multi-purpose Fields' in venue: return 'fields'
    if 'Handball' in venue: return 'handball'
    if 'Basketball' in venue:
        return 'basketball_main' if sub in ('Basketball Court 22', 'Basketball Court 23') else 'basketball_backup'
    if 'Tennis' in venue:
        return 'tennis_main' if sub in ('Tennis Court 1', 'Tennis Court 2', 'Tennis Court 3', 'Tennis Court 4') else 'tennis_backup'
    if 'Squash' in venue:
        return 'squash_main' if sub in ('Squash Court 1', 'Squash Court 2') else 'squash_backup'
    if 'Swimming' in venue: return 'swim'
    if 'Sports Hall 5' in venue: return 'badminton'
    if 'Sports Hall 1' in venue: return 'tabletennis'
    if 'Floorball' in sub: return 'floorball'
    if 'University Sports Centre' in venue: return 'usc_hall'
    if 'University Town' in venue: return 'utsh2'
    return 'other'

# Days each venue-group has training -> front band that day.
TRAIN = {
    'stadium':         {'monday', 'tuesday', 'wednesday', 'thursday', 'friday'},
    'fields':          {'tuesday', 'friday', 'saturday'},
    'handball':        {'monday', 'wednesday', 'thursday', 'friday'},
    'basketball_main': {'monday', 'wednesday', 'friday'},
    'tennis_main':     {'monday', 'wednesday'},
    'squash_main':     {'monday', 'wednesday', 'thursday'},
}
FRONT = {'stadium': 0, 'fields': 1, 'handball': 2, 'basketball_main': 3, 'tennis_main': 4, 'squash_main': 5}
BACKUP = {k: v + 10 for k, v in FRONT.items()}
LOW = {'swim': 20, 'badminton': 21, 'tabletennis': 22, 'floorball': 23, 'usc_hall': 24, 'utsh2': 25,
       'basketball_backup': 13, 'tennis_backup': 14, 'squash_backup': 15, 'other': 25}

def priority(group, day):
    if day == 'saturday' and group == 'fields': return 0             # softball top
    if group == 'usc_hall': return 3 if day == 'wednesday' else 24   # basketball alt, Wed only
    if group in FRONT: return FRONT[group] if day in TRAIN[group] else BACKUP[group]
    return LOW[group]

for day in DAYS:
    path = f'config/schedules/{day}.csv'
    with open(path) as f:
        rows = list(csv.reader(f))
    header, body = rows[0], [r for r in rows[1:] if r]
    out = [(priority(group_of(ven, sub), day), ven, sub, act, hours) for _pri, ven, sub, act, hours in body]
    out.sort(key=lambda x: (x[0], x[2], x[3]))  # (priority, sub, activity) — matches the loader's sort
    with open(path, 'w', newline='') as f:
        w = csv.writer(f)
        w.writerow(header)
        for pri, ven, sub, act, hours in out:
            w.writerow([pri, ven, sub, act, hours])
    print(f'{day}: {len(out)} rows')
