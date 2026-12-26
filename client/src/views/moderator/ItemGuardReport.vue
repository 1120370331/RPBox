<script setup lang="ts">
import type { ItemGuardReport } from '@/api/moderator'

defineProps<{ report?: ItemGuardReport }>()
const labels = {
  pass: '扫描通过，未发现已知威胁',
  review: '需要人工复核',
  high: '发现高风险行为',
  error: '扫描未完成',
}
</script>

<template>
  <section v-if="report" class="guard-report" :class="report.status">
    <header><strong>自动威胁扫描 · {{ labels[report.status] }}</strong>
      <small>规则 {{ report.rules }} · {{ new Date(report.scanned_at).toLocaleString() }}</small>
    </header>
    <small v-if="report.signature_verified">后台扫描记录签名已核验</small>
    <div v-for="(finding, index) in report.findings" :key="index">
      <strong>{{ finding.title }}</strong>
      <p>{{ finding.body }}</p>
    </div>
    <small v-if="report.status !== 'pass'">请人工复核导入代码后决定是否发布。</small>
  </section>
</template>

<style scoped>
.guard-report { margin: 10px 0; padding: 10px 14px; border-left: 3px solid #ba822e; background: #ba822e12; overflow-wrap: anywhere; font-size: 13px; }
.guard-report.pass { border-color: #469373; background: #46937312; }
.guard-report.high { border-color: #c85842; background: #c8584212; }
.guard-report header { display:flex; align-items:center; flex-wrap:wrap; gap: 6px 14px; justify-content:space-between; }
.guard-report > div { margin-top: 8px; }
.guard-report p { margin: 3px 0 6px; white-space: pre-line; }
.guard-report small { opacity: .85; }
</style>
