<script setup lang="ts">
import { demoMode, formatId, inputs, readVariable, status, values, variables, writeVariable } from "../studio";
// 演示模式没有真实串口，读写按钮必须禁用，否则点了只会得到「串口尚未连接」。
const live = () => status.value.connected && !demoMode.value;
</script>

<template>
  <section class="page">
    <header class="page-head">
      <h1>变量读写</h1>
      <div class="page-tools">
        <small>{{ variables.length }} 项 · {{ live() ? "已连接" : demoMode ? "演示模式（无串口）" : "未连接" }}</small>
      </div>
    </header>

    <div class="var-grid">
      <article v-for="entry in variables" :key="entry.ID" class="var-card">
        <header>
          <div>
            <strong>{{ entry.Name }}</strong>
            <small>{{ formatId(entry.ID) }} · {{ entry.Type }}<template v-if="entry.HasUnits"> · {{ entry.Units }}</template></small>
          </div>
          <span class="value">{{ values[entry.ID] ?? "—" }}</span>
        </header>
        <p v-if="entry.HasDescription" class="desc">{{ entry.Description }}</p>
        <div class="var-controls">
          <input
            v-model="inputs[entry.ID]"
            class="var-input"
            :placeholder="entry.Type === 'bool' ? 'true / false' : '目标值'"
            @keyup.enter="writeVariable(entry)"
          />
          <button @click="readVariable(entry)" :disabled="!live()">读</button>
          <button class="primary" @click="writeVariable(entry)" :disabled="!live() || entry.Access === 'read_only'">写</button>
        </div>
      </article>
      <div v-if="variables.length === 0" class="empty">配置中没有变量</div>
    </div>
  </section>
</template>
