//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//

/**
 * 调用方法说明
 * 组件名称<pager v-bind="pageData" v-on:page-click="ajaxpage"></pager>
 *  组件传参：
 *  pageData:{
 *   start:0,
 * 	 page:1,当前页
 * 	 pageSize:2,每页数据量
 * 	 total:0,总共数据量
 * 	 size:7 分页结构 默认7即可
 *  }
 *  父级组件添加：
 *  watch---
 *  列表接口返回后
 *  修改以下值
 *  this.pageData:{
 *  	current
 *  	total
 *  	pageSize
 *  }
 *  methods----
 *  点击分页后执行回调：
 *  ajaxpage(p){
		this.ajaxData.start = this.ajaxData.pageSize*(p - 1);//接口传参修改
		this.getComment();//获取列表
	}
 */
	export default {
		props: ['start','total','pageSize','page','size','notshowtotal'],
        data: function(){
        	return {
				ssize:this.size,
				half:~~(this.size/2),
				jumpTo:null,
				current:this.page || 1
	        }
        },
        methods:{
        	jumpPage:function(p){
        		if (!p) {
        			if (this.jumpTo	> Math.ceil(this.total/this.pageSize)) {
	        			this.jumpTo = null;
        				return;
        			}
        			 p = this.jumpTo
        			this.jumpTo = null;
        		}
        		// if (this.start != undefined) {
        			let start = (p-1) * this.pageSize;
        		// }
    			// this.$emit('page-click', p);
          		this.$emit('page-click', p, start)
        	}
        },
        computed:{
        	getLoop:function(){
        		// this.current = ~~(this.start/this.pageSize)+1;

        		let b = this.current - this.half,
        			e = this.current + this.half,
        			page = Math.ceil(this.total/this.pageSize),
        			returnPage = [];

        		if (page <= 9) {
		            b = 1;
		            e = page;
		        }else{
		            if(this.current == page - this.half){
		                b--;
		            }

		            if(b < 1){
		                b = 1;
		                e = b+this.ssize;
		            }else if(b == 3){
		                b = 1;
		            }

		            if(this.current == 1 + this.half){
		                e++;
		            }

		            if(e>page){
		                e=page;
		                if(b!=1)
		                    b=e-this.ssize;
		                if(b<1) b=1;
		            }
		        }
	            if (b != 1) {
	            	returnPage.push({page:1,page_show:1})
	            	if (b != 2) {
	            		returnPage.push({page:(Math.round((b-1)/2)),page_show:'...'})	
	            	}
	            }
	            for (let i = b; i <= e; i++) {
            		returnPage.push({page:i,page_show:i})
	            }
	            if (page > 9) {
	            	returnPage.push({page:null,page_show:'input'})
	            }
	            if (e != page) {
	            	returnPage.push({page:page,page_show:page})
	            } else {
	            	if (page > 9) {
		                var ipt = returnPage.pop();
		                var last_p = returnPage.pop();
		                returnPage.push(ipt,last_p);
		            }
	            }
        		return returnPage;
        	},
        },
        watch:{
        	start:function(){
        		this.current = ~~(this.start/this.pageSize)+1;
        	},
        	page:function(){
        		this.current = this.page
        	}
        },
		template:'__template__'
	}

