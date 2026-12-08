/**
 * Google-hosted Gmail newsletter retention template.
 *
 * Paste this file into a private Apps Script project owned by the mailbox
 * that will be cleaned, or provision that project with
 * appsscript_provision_recipe when features.apps_script is enabled.
 * Google’s daily trigger runs it. gsuite-mcp does not host the schedule
 * and does not install the trigger. script.projects and script.processes
 * are requested only when features.apps_script is on.
 *
 * Safety:
 * - DRY_RUN defaults to true. previewNewsletterRetention() always forces
 *   dry-run, including after Script Property DRY_RUN is set to false.
 * - The only mailbox mutation is Gmail.Users.Messages.trash(id). That moves
 *   one message to recoverable Trash. This file never calls Messages.delete,
 *   Threads.trash, permanentlyDelete, or GmailApp trash helpers.
 * - A message is trashed only when it has the retention label, is old enough,
 *   matches an approved sender or list, and has no protection reason.
 * - Conversation state is read again immediately before each trash call.
 * - Approved sender and list identities belong in Script Properties, not here.
 * - Logs and the returned report contain counts, Gmail ids, and reason codes.
 *   They do not contain addresses, list ids, subjects, or message bodies.
 *
 * Runtime: Apps Script V8. Advanced service identifier must be exactly Gmail.
 *
 * Entry points:
 * - previewNewsletterRetention  zero-mutation report
 * - runNewsletterRetention      trigger handler; honors the dry-run switch
 * - installDailyTrigger         one daily trigger, reuses or dedupes
 * - removeTriggers              removes triggers for this handler only
 * - listRetentionTriggers       read-only trigger count
 *
 * Do not rename runNewsletterRetention without updating RUN_HANDLER.
 */

var RETENTION_LABEL = 'newsletters-retention';
var KEEP_LABEL = 'newsletters-keep';
var RETENTION_DAYS = 30;
var DRY_RUN = true;
var MAX_MESSAGES_PER_RUN = 25;

// Leave these empty in the repository copy. Real identities go in Script
// Properties APPROVED_SENDERS and APPROVED_LISTS (comma-separated or one
// per line). Placeholder shape, not a configured filter:
//   sender@example.com
//   list-name.example.com
var APPROVED_SENDER_FILTERS = [];
var APPROVED_LIST_FILTERS = [];

var RUN_HANDLER = 'runNewsletterRetention';
var DAY_MS = 24 * 60 * 60 * 1000;
var MAX_FILTERS = 50;
var MAX_QUERY_LENGTH = 1800;
var LOCK_WAIT_MS = 20000;

var EMAIL_RE = /^[a-z0-9](?:[a-z0-9._%+-]*[a-z0-9])?@[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)+$/i;
var DOMAIN_RE = /^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)+$/i;
var LIST_RE = /^[a-z0-9](?:[a-z0-9_+-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9_+-]*[a-z0-9])?)+$/i;
var GMAIL_ID_RE = /^[A-Za-z0-9_-]{8,}$/;
var LABEL_RE = /^[A-Za-z0-9][A-Za-z0-9 _./&+-]*$/;

function previewNewsletterRetention() {
  return executeRetention_(true);
}

function runNewsletterRetention() {
  return executeRetention_(false);
}

function installDailyTrigger() {
  return withScriptLock_('installDailyTrigger', function () {
    assertServices_();
    var config = loadRetentionConfig_(false);
    if (config.dryRun) {
      throw new Error(
        'installDailyTrigger refused: effective mode is dry-run. ' +
          'Set Script Property DRY_RUN to false only after the owner approves ' +
          'previewNewsletterRetention, run runNewsletterRetention once, verify ' +
          'Trash readback, then install the daily trigger.'
      );
    }
    var result = syncDailyTrigger_();
    result.installed = true;
    result.handler = RUN_HANDLER;
    result.mode = 'live';
    return result;
  });
}

function removeTriggers() {
  return withScriptLock_('removeTriggers', function () {
    var matching = listHandlerTriggers_();
    var deleted = deleteTriggers_(matching);
    var remaining = listHandlerTriggers_().length;
    if (deleted.failures.length || remaining !== 0) {
      throw new Error(
        'removeTriggers failed: removed=' + deleted.removed +
          ' remaining=' + remaining +
          (deleted.failures.length ? ' errors=' + deleted.failures.join('; ') : '')
      );
    }
    return { removed: deleted.removed, remaining: 0, handler: RUN_HANDLER };
  });
}

function listRetentionTriggers() {
  var matching = listHandlerTriggers_();
  return {
    handler: RUN_HANDLER,
    count: matching.length,
    duplicates: matching.length > 1
  };
}

function executeRetention_(forceDryRun) {
  var operation = forceDryRun ? 'previewNewsletterRetention' : 'runNewsletterRetention';
  return withScriptLock_(operation, function () {
    assertServices_();
    var config = loadRetentionConfig_(forceDryRun);
    var labels = resolveRequiredLabels_();
    var listed = listRetentionCandidates_(config);
    var ctx = {
      retentionLabelId: labels.retentionId,
      keepLabelId: labels.keepId,
      cutoffMs: Date.now() - config.retentionDays * DAY_MS,
      senders: config.senders,
      lists: config.lists
    };
    var report = evaluateCandidates_(listed, ctx, config);
    console.log(JSON.stringify({ event: 'newsletter_retention_report', report: report }));
    if (config.dryRun && report.trashed_count !== 0) {
      throw new Error('dry-run invariant failed: a message was counted as trashed');
    }
    if (report.failures.length) {
      var ids = [];
      for (var i = 0; i < report.failures.length; i++) {
        ids.push(report.failures[i].message_id);
      }
      throw new Error(
        'newsletter retention ' + report.mode + ' finished with ' +
          report.failures.length + ' failure(s); message ids: ' + ids.join(',')
      );
    }
    return report;
  });
}

function evaluateCandidates_(listed, ctx, config) {
  var report = emptyReport_(config, listed);
  var cache = {};
  var refs = listed.refs;
  var scanned = [];
  var readFailed = false;
  var i;

  for (i = 0; i < refs.length; i++) {
    try {
      scanned.push({ ok: true, item: evaluateRef_(refs[i], ctx, cache, false) });
    } catch (err) {
      readFailed = true;
      scanned.push({
        ok: false,
        id: safeId_(refs[i].id),
        threadId: safeId_(refs[i].threadId),
        err: err
      });
    }
  }

  // A read failure or a dry-run finishes with zero trash calls. Live trash
  // starts only after every candidate in this bounded page was readable.
  if (config.dryRun || readFailed) {
    for (i = 0; i < scanned.length; i++) {
      if (!scanned[i].ok) {
        recordFailure_(report, scanned[i].id, scanned[i].threadId, 'read', scanned[i].err);
      } else {
        pushDecision_(report, scanned[i].item.messageId, scanned[i].item.threadId, scanned[i].item.decision, false);
      }
    }
    tallyReport_(report);
    report.mutation_count = 0;
    return report;
  }

  for (i = 0; i < scanned.length; i++) {
    var item = scanned[i].item;
    if (item.decision.disposition !== 'eligible') {
      pushDecision_(report, item.messageId, item.threadId, item.decision, false);
      continue;
    }
    try {
      var fresh = evaluateRef_(refs[i], ctx, cache, true);
      if (fresh.decision.disposition !== 'eligible') {
        pushDecision_(report, fresh.messageId, fresh.threadId, fresh.decision, false);
        continue;
      }
      trashAndVerify_(fresh.messageId, false);
      pushDecision_(report, fresh.messageId, fresh.threadId, {
        disposition: 'trashed',
        protection_reasons: [],
        scope_reasons: []
      }, true);
    } catch (err) {
      recordFailure_(report, item.messageId, item.threadId, 'trash', err);
      report.stopped_early = true;
      for (var j = i + 1; j < scanned.length; j++) {
        var pending = scanned[j].item;
        pushDecision_(report, pending.messageId, pending.threadId, {
          disposition: 'not_processed',
          protection_reasons: pending.decision.protection_reasons || [],
          scope_reasons: pending.decision.scope_reasons || []
        }, false);
      }
      break;
    }
  }

  tallyReport_(report);
  report.mutation_count = report.trashed_count;
  return report;
}

function evaluateRef_(ref, ctx, cache, fresh) {
  if (!isGmailId_(ref.id)) {
    throw new Error('candidate id was rejected');
  }
  var message = getMessageMeta_(ref.id);
  if (message.id && message.id !== ref.id) {
    throw new Error('message id mismatch');
  }
  var threadId = message.threadId;
  if (!isGmailId_(threadId)) {
    throw new Error('thread id was rejected');
  }
  var thread = null;
  if (!fresh && cache[threadId]) {
    thread = cache[threadId];
  } else {
    thread = getThreadForProtection_(threadId);
    if (!fresh) cache[threadId] = thread;
  }
  var decision = classifyRetentionMessage_(classifyInputFromGmail_(message, thread, ctx, ref.foundViaSnoozeSearch === true));
  return { messageId: ref.id, threadId: threadId, decision: decision };
}

/**
 * Pure retention decision. input fields:
 * messageId, labelIds, internalDateMs, fromHeader, listHeader,
 * retentionLabelId, keepLabelId, cutoffMs, senders, lists,
 * threadMessages: [{id, labelIds}], foundViaSnoozeSearch.
 * In-scope protection reasons:
 * starred, important, snoozed, explicit_keep_label, thread_has_user_reply.
 */
function classifyRetentionMessage_(input) {
  var labels = input.labelIds || [];
  var scope = [];

  if (labels.indexOf('TRASH') !== -1) scope.push('in_trash');
  if (labels.indexOf('SPAM') !== -1) scope.push('in_spam');
  if (labels.indexOf('SENT') !== -1 || labels.indexOf('DRAFT') !== -1) scope.push('sent_or_draft');
  if (labels.indexOf('CHAT') !== -1) scope.push('chat');
  if (!input.retentionLabelId || labels.indexOf(input.retentionLabelId) === -1) {
    scope.push('missing_retention_label');
  }
  if (!isFiniteNumber_(input.internalDateMs)) scope.push('missing_date');
  else if (input.internalDateMs > input.cutoffMs) scope.push('newer_than_retention');
  if (!identityMatches_(input)) scope.push('not_approved_sender_or_list');
  if (!input.threadMessages || !input.threadMessages.length) scope.push('thread_unreadable');

  if (scope.length) {
    return { disposition: 'out_of_scope', protection_reasons: [], scope_reasons: scope };
  }

  var reasons = [];
  if (labels.indexOf('STARRED') !== -1) reasons.push('starred');
  if (labels.indexOf('IMPORTANT') !== -1) reasons.push('important');
  if (
    input.foundViaSnoozeSearch === true ||
    labels.indexOf('SNOOZED') !== -1 ||
    threadHasLabel_(input.threadMessages, 'SNOOZED')
  ) {
    reasons.push('snoozed');
  }
  if (
    input.keepLabelId &&
    (labels.indexOf(input.keepLabelId) !== -1 || threadHasLabel_(input.threadMessages, input.keepLabelId))
  ) {
    reasons.push('explicit_keep_label');
  }
  if (threadHasUserReply_(input.threadMessages, input.messageId)) {
    reasons.push('thread_has_user_reply');
  }

  if (reasons.length) {
    return { disposition: 'protected', protection_reasons: reasons, scope_reasons: [] };
  }
  return { disposition: 'eligible', protection_reasons: [], scope_reasons: [] };
}

function identityMatches_(input) {
  if (senderApproved_(emailsInFrom_(input.fromHeader), input.senders || [])) return true;
  var listId = listIdToken_(input.listHeader);
  var lists = input.lists || [];
  for (var i = 0; i < lists.length; i++) {
    if (listId && listId === lists[i]) return true;
  }
  return false;
}

function threadHasLabel_(threadMessages, labelId) {
  for (var i = 0; i < threadMessages.length; i++) {
    var labels = threadMessages[i].labelIds || [];
    if (labels.indexOf(labelId) !== -1) return true;
  }
  return false;
}

function threadHasUserReply_(threadMessages, candidateId) {
  for (var i = 0; i < threadMessages.length; i++) {
    var message = threadMessages[i];
    if (!message || message.id === candidateId) continue;
    var labels = message.labelIds || [];
    if (labels.indexOf('SENT') !== -1 && labels.indexOf('DRAFT') === -1) return true;
  }
  return false;
}

function emailsInFrom_(value) {
  var matches = String(value || '').match(/[a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,}/ig);
  var emails = [];
  if (!matches) return emails;
  for (var i = 0; i < matches.length; i++) {
    var email = matches[i].toLowerCase();
    if (emails.indexOf(email) === -1) emails.push(email);
  }
  return emails;
}

function senderApproved_(emails, approvedSenders) {
  for (var i = 0; i < emails.length; i++) {
    var email = emails[i];
    var domain = email.split('@')[1] || '';
    for (var j = 0; j < approvedSenders.length; j++) {
      var approved = approvedSenders[j];
      if (approved.indexOf('@') !== -1) {
        if (email === approved) return true;
      } else if (domain === approved || domainEndsWith_(domain, approved)) {
        return true;
      }
    }
  }
  return false;
}

function domainEndsWith_(domain, approved) {
  var suffix = '.' + approved;
  return domain.length > suffix.length && domain.substring(domain.length - suffix.length) === suffix;
}

function listIdToken_(value) {
  var text = String(value || '').trim().toLowerCase();
  if (!text) return '';
  var bracket = text.match(/<([^>]+)>/);
  var token = (bracket ? bracket[1] : text).trim();
  token = token.replace(/^mailto:/, '').trim();
  if (!bracket && token.indexOf(' ') !== -1) {
    var parts = token.split(/\s+/);
    token = parts[parts.length - 1];
  }
  return token;
}

function buildRetentionQuery_(config, snoozedMode) {
  var terms = [];
  var i;
  for (i = 0; i < config.senders.length; i++) {
    terms.push('from:"' + config.senders[i] + '"');
  }
  for (i = 0; i < config.lists.length; i++) {
    terms.push('list:"' + config.lists[i] + '"');
  }
  if (!terms.length) {
    throw new Error('refusing to build a retention query without approved sender or list filters');
  }
  var query = [
    'label:' + quoteSearchLabel_(config.retentionLabel),
    'older_than:' + String(config.retentionDays) + 'd',
    '-in:trash',
    '-in:spam',
    '-in:drafts',
    '-in:sent',
    '-in:chats',
    snoozedMode === 'only' ? 'is:snoozed' : '-is:snoozed',
    '(' + terms.join(' OR ') + ')'
  ].join(' ');
  if (query.length > MAX_QUERY_LENGTH) {
    throw new Error('approved filter query is too long; use fewer sender or list entries');
  }
  return query;
}

function quoteSearchLabel_(name) {
  var text = String(name || '').trim();
  if (!text || !LABEL_RE.test(text)) {
    throw new Error('retention label name is empty or contains characters that are unsafe in a Gmail query');
  }
  return '"' + text + '"';
}

function loadRetentionConfig_(forceDryRun) {
  var props = scriptProperties_();
  var retentionDays = readBoundedInt_(
    props.getProperty('RETENTION_DAYS'),
    RETENTION_DAYS,
    1,
    3650,
    'RETENTION_DAYS'
  );
  var maxMessages = readBoundedInt_(
    props.getProperty('MAX_MESSAGES_PER_RUN'),
    MAX_MESSAGES_PER_RUN,
    1,
    500,
    'MAX_MESSAGES_PER_RUN'
  );
  var dryRun = effectiveDryRun_(forceDryRun, props.getProperty('DRY_RUN'), DRY_RUN);
  var filters = loadApprovedFilters_(props);
  if (!filters.senders.length && !filters.lists.length) {
    throw new Error(
      'refusing to run: no approved sender or list filters. Set Script Properties ' +
        'APPROVED_SENDERS and/or APPROVED_LISTS. Real addresses stay in Script Properties, not in this file.'
    );
  }
  return {
    retentionLabel: RETENTION_LABEL,
    keepLabel: KEEP_LABEL,
    retentionDays: retentionDays,
    maxMessages: maxMessages,
    dryRun: dryRun,
    senders: filters.senders,
    lists: filters.lists
  };
}

function loadApprovedFilters_(props) {
  var senders = [];
  var lists = [];
  collectApproved_(senders, APPROVED_SENDER_FILTERS, 'sender');
  collectApproved_(lists, APPROVED_LIST_FILTERS, 'list');
  collectApproved_(senders, splitProperty_(props.getProperty('APPROVED_SENDERS')), 'sender');
  collectApproved_(lists, splitProperty_(props.getProperty('APPROVED_LISTS')), 'list');
  if (senders.length > MAX_FILTERS || lists.length > MAX_FILTERS) {
    throw new Error('too many approved sender or list filters (max ' + MAX_FILTERS + ' each)');
  }
  return { senders: senders, lists: lists };
}

function collectApproved_(target, values, kind) {
  var entries = values || [];
  for (var i = 0; i < entries.length; i++) {
    var normalized = normalizeApprovedEntry_(entries[i], kind);
    if (!normalized) continue;
    if (target.indexOf(normalized) === -1) target.push(normalized);
  }
}

function normalizeApprovedEntry_(value, kind) {
  var text = String(value || '').trim().toLowerCase();
  if (!text) return '';
  if (kind === 'list') text = listIdToken_(text);
  var ok = kind === 'sender' ? (EMAIL_RE.test(text) || DOMAIN_RE.test(text)) : LIST_RE.test(text);
  if (!ok) {
    if (kind === 'sender') {
      throw new Error(
        'An APPROVED_SENDERS entry is not a plain email or domain. ' +
          'Use comma-separated emails or domains with no search operators.'
      );
    }
    throw new Error(
      'An APPROVED_LISTS entry is not a plain list id. ' +
        'Use comma-separated list ids with no search operators.'
    );
  }
  return text;
}

function splitProperty_(value) {
  if (value == null) return [];
  return String(value).split(/[,\n]/);
}

function effectiveDryRun_(forceDryRun, propertyValue, constantValue) {
  if (forceDryRun) return true;
  if (propertyValue == null || String(propertyValue).trim() === '') {
    return strictBool_(constantValue, 'DRY_RUN constant');
  }
  return strictBool_(String(propertyValue).trim().toLowerCase(), 'Script Property DRY_RUN');
}

function strictBool_(value, label) {
  if (value === true || value === 'true') return true;
  if (value === false || value === 'false') return false;
  throw new Error(label + ' must be true or false');
}

function readBoundedInt_(raw, fallback, min, max, label) {
  var blank = raw == null || String(raw).trim() === '';
  var source = blank ? String(fallback) : String(raw).trim();
  if (!/^-?\d+$/.test(source)) {
    throw new Error(label + ' must be an integer from ' + min + ' to ' + max);
  }
  var value = Number(source);
  if (value < min || value > max) {
    throw new Error(label + ' must be an integer from ' + min + ' to ' + max);
  }
  return value;
}

function listRetentionCandidates_(config) {
  var main = listQuery_(buildRetentionQuery_(config, 'exclude'), config.maxMessages);
  var refs = [];
  var seen = {};
  var i;
  for (i = 0; i < main.refs.length; i++) {
    seen[main.refs[i].id] = true;
    refs.push({
      id: main.refs[i].id,
      threadId: main.refs[i].threadId,
      foundViaSnoozeSearch: false
    });
  }
  var truncated = main.truncated;
  var snoozeScan = 'complete';
  if (refs.length >= config.maxMessages) {
    truncated = true;
    snoozeScan = 'not_run';
  } else {
    var snooze = listQuery_(buildRetentionQuery_(config, 'only'), config.maxMessages - refs.length);
    for (i = 0; i < snooze.refs.length; i++) {
      if (seen[snooze.refs[i].id]) continue;
      seen[snooze.refs[i].id] = true;
      refs.push({
        id: snooze.refs[i].id,
        threadId: snooze.refs[i].threadId,
        foundViaSnoozeSearch: true
      });
    }
    if (snooze.truncated) truncated = true;
  }
  return { refs: refs, truncated: truncated, snoozeScan: snoozeScan };
}

function listQuery_(query, cap) {
  var refs = [];
  var pageToken = '';
  var truncated = false;
  while (refs.length < cap) {
    var pageSize = Math.min(100, cap - refs.length);
    var response = listCandidatePage_(query, pageToken, pageSize);
    var messages = (response && response.messages) || [];
    if (!messages.length) {
      if (response && response.nextPageToken) truncated = true;
      break;
    }
    for (var i = 0; i < messages.length && refs.length < cap; i++) {
      if (!messages[i] || !messages[i].id) continue;
      refs.push({ id: messages[i].id, threadId: messages[i].threadId || '' });
    }
    if (refs.length >= cap) {
      if (response.nextPageToken) truncated = true;
      break;
    }
    if (!response.nextPageToken) break;
    pageToken = response.nextPageToken;
  }
  return { refs: refs, truncated: truncated };
}

function listCandidatePage_(query, pageToken, pageSize) {
  var args = { q: query, maxResults: pageSize };
  if (pageToken) args.pageToken = pageToken;
  try {
    return Gmail.Users.Messages.list('me', args) || {};
  } catch (err) {
    throw new Error('listing retention candidates failed: ' + sanitize_(err));
  }
}

function resolveRequiredLabels_() {
  assertGmailAppLabel_(RETENTION_LABEL, 'retention');
  assertGmailAppLabel_(KEEP_LABEL, 'keep');
  var byName = listLabelsByName_();
  var retentionId = byName[RETENTION_LABEL];
  var keepId = byName[KEEP_LABEL];
  if (!retentionId || !keepId) {
    throw new Error('retention or keep label id could not be resolved. Create both labels before running.');
  }
  return { retentionId: retentionId, keepId: keepId };
}

function assertGmailAppLabel_(name, purpose) {
  var label;
  try {
    label = GmailApp.getUserLabelByName(name);
  } catch (err) {
    throw new Error('GmailApp label lookup failed for the ' + purpose + ' label: ' + sanitize_(err));
  }
  if (!label) {
    throw new Error(
      purpose + ' label is missing. Create it with gmail_create_label before running. Configured name: ' + name
    );
  }
}

function listLabelsByName_() {
  var response;
  try {
    response = Gmail.Users.Labels.list('me') || {};
  } catch (err) {
    throw new Error('listing labels failed: ' + sanitize_(err));
  }
  var byName = {};
  var labels = response.labels || [];
  for (var i = 0; i < labels.length; i++) {
    if (labels[i] && labels[i].name && labels[i].id) byName[labels[i].name] = labels[i].id;
  }
  return byName;
}

function getMessageMeta_(id) {
  var metadata = getMessageFormat_(id, 'metadata');
  if (headerValue_(metadata, 'From') || headerValue_(metadata, 'List-Id')) return metadata;
  return getMessageFormat_(id, 'full');
}

function getMessageFormat_(id, format) {
  var args = { format: format };
  if (format === 'metadata') args.metadataHeaders = ['From', 'List-Id'];
  try {
    return Gmail.Users.Messages.get('me', id, args);
  } catch (err) {
    throw new Error('reading message ' + id + ' failed: ' + sanitize_(err));
  }
}

function getThreadForProtection_(threadId) {
  try {
    var thread = Gmail.Users.Threads.get('me', threadId, { format: 'metadata' });
    if (!thread || !thread.messages || !thread.messages.length) {
      throw new Error('thread returned no messages');
    }
    return thread;
  } catch (err) {
    throw new Error('reading thread ' + threadId + ' failed: ' + sanitize_(err));
  }
}

function headerValue_(message, name) {
  var headers = message && message.payload && message.payload.headers;
  if (!headers) return '';
  var want = String(name || '').toLowerCase();
  for (var i = 0; i < headers.length; i++) {
    if (headers[i] && String(headers[i].name || '').toLowerCase() === want) {
      return String(headers[i].value || '');
    }
  }
  return '';
}

function classifyInputFromGmail_(message, thread, ctx, foundViaSnoozeSearch) {
  var threadMessages = [];
  var messages = (thread && thread.messages) || [];
  for (var i = 0; i < messages.length; i++) {
    threadMessages.push({ id: messages[i].id, labelIds: messages[i].labelIds || [] });
  }
  return {
    messageId: message.id,
    labelIds: message.labelIds || [],
    internalDateMs: Number(message.internalDate),
    fromHeader: headerValue_(message, 'From'),
    listHeader: headerValue_(message, 'List-Id'),
    retentionLabelId: ctx.retentionLabelId,
    keepLabelId: ctx.keepLabelId,
    cutoffMs: ctx.cutoffMs,
    senders: ctx.senders,
    lists: ctx.lists,
    threadMessages: threadMessages,
    foundViaSnoozeSearch: foundViaSnoozeSearch
  };
}

/**
 * Only mutation in this file. Trashes one message id and reads it back.
 * Callers must already have re-read thread state and decided the message
 * is eligible. dryRun must be false; the check is repeated here.
 */
function trashAndVerify_(messageId, dryRun) {
  if (dryRun) throw new Error('refusing to trash: dry-run is active');
  if (!isGmailId_(messageId)) throw new Error('refusing to trash: message id was rejected');
  var trashed;
  try {
    trashed = Gmail.Users.Messages.trash('me', messageId);
  } catch (err) {
    throw new Error('trash failed: ' + sanitize_(err));
  }
  if (hasLabel_(trashed, 'TRASH')) return true;
  var fresh;
  try {
    fresh = Gmail.Users.Messages.get('me', messageId, { format: 'minimal' });
  } catch (err) {
    throw new Error('trash readback failed: ' + sanitize_(err));
  }
  if (!hasLabel_(fresh, 'TRASH')) {
    throw new Error('trash readback failed: message is not in Trash');
  }
  return true;
}

function hasLabel_(message, labelId) {
  var labels = message && message.labelIds;
  if (!labels) return false;
  return labels.indexOf(labelId) !== -1;
}

function syncDailyTrigger_() {
  var before = planRetentionTriggers_(readProjectTriggers_());
  var deleted = deleteTriggers_(before.remove);
  if (deleted.failures.length) {
    throw new Error(
      'installDailyTrigger failed while removing duplicate triggers: ' + deleted.failures.join('; ')
    );
  }
  var created = false;
  if (before.create) {
    try {
      ScriptApp.newTrigger(RUN_HANDLER).timeBased().everyDays(1).atHour(3).create();
      created = true;
    } catch (err) {
      throw new Error(
        'installDailyTrigger failed to create the daily trigger: ' + sanitize_(err) +
          '. Authorize installable triggers in the Apps Script editor as the mailbox owner.'
      );
    }
  }
  var after = listHandlerTriggers_();
  if (after.length !== 1) {
    throw new Error(
      'installDailyTrigger failed: expected 1 trigger for ' + RUN_HANDLER + ', found ' + after.length
    );
  }
  return { reused: !created, created: created, count: after.length };
}

function planRetentionTriggers_(triggers) {
  var matching = [];
  var list = triggers || [];
  for (var i = 0; i < list.length; i++) {
    var handler = '';
    try {
      handler = typeof list[i].getHandlerFunction === 'function'
        ? list[i].getHandlerFunction()
        : list[i].handler;
    } catch (err) {
      throw new Error('reading a project trigger failed: ' + sanitize_(err));
    }
    if (handler === RUN_HANDLER) matching.push(list[i]);
  }
  return {
    matching: matching,
    remove: matching.slice(1),
    create: matching.length === 0
  };
}

function listHandlerTriggers_() {
  return planRetentionTriggers_(readProjectTriggers_()).matching;
}

function readProjectTriggers_() {
  try {
    return ScriptApp.getProjectTriggers();
  } catch (err) {
    throw new Error('reading project triggers failed: ' + sanitize_(err));
  }
}

function deleteTriggers_(triggers) {
  var failures = [];
  var removed = 0;
  var list = triggers || [];
  for (var i = 0; i < list.length; i++) {
    try {
      ScriptApp.deleteTrigger(list[i]);
      removed++;
    } catch (err) {
      failures.push(sanitize_(err));
    }
  }
  return { removed: removed, failures: failures };
}

function assertServices_() {
  if (typeof Gmail === 'undefined' || !Gmail.Users || !Gmail.Users.Messages || !Gmail.Users.Messages.trash) {
    throw new Error(
      'Advanced Gmail service is not enabled. In the Apps Script editor choose Services, ' +
        'add Gmail API, and set the identifier to Gmail. This does not add scopes to gsuite-mcp.'
    );
  }
  if (typeof GmailApp === 'undefined' || !GmailApp.getUserLabelByName) {
    throw new Error('GmailApp is unavailable in this project.');
  }
}

function scriptProperties_() {
  try {
    return PropertiesService.getScriptProperties();
  } catch (err) {
    throw new Error('failed to read Script Properties: ' + sanitize_(err));
  }
}

function withScriptLock_(operation, fn) {
  var lock;
  try {
    lock = LockService.getScriptLock();
  } catch (err) {
    throw new Error(operation + ' failed: script lock is unavailable: ' + sanitize_(err));
  }
  var acquired = false;
  try {
    acquired = lock.tryLock(LOCK_WAIT_MS);
  } catch (err) {
    throw new Error(operation + ' failed: script lock request failed: ' + sanitize_(err));
  }
  if (!acquired) {
    throw new Error(operation + ' failed: another run holds the script lock');
  }
  try {
    return fn();
  } finally {
    try {
      lock.releaseLock();
    } catch (err) {
      console.log(JSON.stringify({
        event: 'script_lock_release_failed',
        operation: operation,
        detail: sanitize_(err)
      }));
    }
  }
}

function emptyReport_(config, listed) {
  return {
    mode: config.dryRun ? 'dry_run' : 'live',
    retention_days: config.retentionDays,
    max_messages_per_run: config.maxMessages,
    approved_sender_count: config.senders.length,
    approved_list_count: config.lists.length,
    candidates: 0,
    truncated: listed.truncated === true,
    snooze_scan: listed.snoozeScan,
    stopped_early: false,
    eligible_count: 0,
    protected_count: 0,
    out_of_scope_count: 0,
    trashed_count: 0,
    not_processed_count: 0,
    failed_count: 0,
    mutation_count: 0,
    reason_counts: {
      starred: 0,
      important: 0,
      snoozed: 0,
      explicit_keep_label: 0,
      thread_has_user_reply: 0
    },
    failures: [],
    messages: []
  };
}

function pushDecision_(report, messageId, threadId, decision, trashVerified) {
  report.messages.push({
    message_id: messageId,
    thread_id: threadId,
    disposition: decision.disposition,
    protection_reasons: decision.protection_reasons || [],
    scope_reasons: decision.scope_reasons || [],
    trash_verified: trashVerified === true
  });
}

function recordFailure_(report, messageId, threadId, operation, err) {
  report.failures.push({
    message_id: messageId,
    operation: operation,
    detail: sanitize_(err)
  });
  pushDecision_(report, messageId, threadId, {
    disposition: 'failed',
    protection_reasons: [],
    scope_reasons: []
  }, false);
}

function tallyReport_(report) {
  var reasonCounts = {
    starred: 0,
    important: 0,
    snoozed: 0,
    explicit_keep_label: 0,
    thread_has_user_reply: 0
  };
  var eligible = 0;
  var protectedCount = 0;
  var outOfScope = 0;
  var trashed = 0;
  var notProcessed = 0;
  for (var i = 0; i < report.messages.length; i++) {
    var row = report.messages[i];
    if (row.disposition === 'eligible' || row.disposition === 'trashed') eligible++;
    if (row.disposition === 'protected') {
      protectedCount++;
      var reasons = row.protection_reasons || [];
      for (var r = 0; r < reasons.length; r++) {
        if (Object.prototype.hasOwnProperty.call(reasonCounts, reasons[r])) reasonCounts[reasons[r]]++;
      }
    }
    if (row.disposition === 'out_of_scope') outOfScope++;
    if (row.disposition === 'trashed') trashed++;
    if (row.disposition === 'not_processed') notProcessed++;
  }
  report.candidates = report.messages.length;
  report.eligible_count = eligible;
  report.protected_count = protectedCount;
  report.out_of_scope_count = outOfScope;
  report.trashed_count = trashed;
  report.not_processed_count = notProcessed;
  report.failed_count = report.failures.length;
  report.reason_counts = reasonCounts;
}

function safeId_(value) {
  return isGmailId_(value) ? value : 'rejected';
}

function isGmailId_(value) {
  return GMAIL_ID_RE.test(String(value || ''));
}

function isFiniteNumber_(value) {
  return typeof value === 'number' && value === value && value !== Infinity && value !== -Infinity;
}

function sanitize_(err) {
  var text = String(err && err.message ? err.message : err);
  return text
    .replace(/\b(from|list):"[^"]*"/gi, '$1:"[redacted]"')
    .replace(/\b(from|list):[^\s)]+/gi, '$1:[redacted]')
    .replace(/[a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,}/ig, '[redacted-email]')
    .replace(/\s+/g, ' ')
    .slice(0, 300);
}
