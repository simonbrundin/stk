<template>
  <div class="container">
    <h1>Health Check</h1>
    
    <div v-if="loading" class="loading">Loading...</div>
    
    <div v-else-if="error" class="error">
      <p>Error: {{ error }}</p>
      <button @click="fetchHealth">Retry</button>
    </div>
    
    <div v-else-if="healthData" class="health-data">
      <p><strong>Status:</strong> {{ healthData.status }}</p>
      <p><strong>Version:</strong> {{ healthData.version || 'N/A' }}</p>
      <p><strong>Timestamp:</strong> {{ healthData.timestamp }}</p>
      <button @click="fetchHealth">Refresh</button>
    </div>
  </div>
</template>

<script setup lang="ts">
const loading = ref(true)
const error = ref<string | null>(null)
const healthData = ref<{
  status: string
  version?: string
  timestamp: string
} | null>(null)

async function fetchHealth() {
  loading.value = true
  error.value = null
  
  try {
    const response = await fetch('/api/health')
    if (!response.ok) {
      throw new Error(`HTTP ${response.status}`)
    }
    healthData.value = await response.json()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Unknown error'
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  fetchHealth()
})
</script>

<style scoped>
.container {
  max-width: 600px;
  margin: 2rem auto;
  padding: 1.25rem;
  background: var(--color-surface);
  border: 1px solid var(--color-border);
  border-radius: var(--radius);
  box-shadow: var(--shadow);
}

h1 {
  margin-top: 0;
  color: var(--color-primary);
  font-family: var(--font-heading);
}

.loading {
  color: var(--color-muted);
}

.error {
  color: var(--color-danger);
  background: var(--color-danger-bg);
  padding: 1rem;
  border-radius: var(--radius-sm);
}

.health-data {
  background: var(--color-accent-soft);
  padding: 1rem;
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-border-strong);
}

.health-data p {
  margin: 0.5rem 0;
}

button {
  margin-top: 1rem;
  padding: 0.5rem 1rem;
  background: var(--color-accent);
  color: var(--color-white);
  border: none;
  border-radius: var(--radius-sm);
  font-family: var(--font-body);
  font-weight: 600;
  cursor: pointer;
}

button:hover {
  background: var(--color-primary);
}
</style>
